//go:build e2e

// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package e2e

import (
	"os"
	"os/exec"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const ciliumCRDManifest = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: ciliumloadbalancerippools.cilium.io
spec:
  group: cilium.io
  names:
    kind: CiliumLoadBalancerIPPool
    listKind: CiliumLoadBalancerIPPoolList
    plural: ciliumloadbalancerippools
    singular: ciliumloadbalancerippool
  scope: Cluster
  versions:
    - name: v2
      served: true
      storage: true
      schema:
        openAPIV3Schema:
          type: object
          x-kubernetes-preserve-unknown-fields: true
`

const dynamicPrefixManifest = `apiVersion: prefix.walnuts.dev/v1alpha1
kind: DynamicPrefix
metadata:
  name: e2e-isp-ipv6
spec:
  source:
    type: Netlink
    interface: lo
  transition:
    drainDuration: 10m
    maxDrainingPrefixes: 2
`

const dynamicIPPoolManifest = `apiVersion: prefix.walnuts.dev/v1alpha1
kind: DynamicIPPool
metadata:
  name: e2e-public-v6-lb-pool
spec:
  prefixRef:
    name: e2e-isp-ipv6
  derivation:
    subnet:
      subnetID: 241
      prefixLength: 64
  target:
    provider: CiliumLoadBalancerIPPool
    name: e2e-cilium-pool
    ciliumLoadBalancerIPPool:
      allowFirstLastIPs: "No"
`

func kubectl(args ...string) (string, error) {
	return kubectlInput("", args...)
}

func kubectlInput(input string, args ...string) (string, error) {
	cmd := exec.Command("kubectl", args...)
	cmd.Env = append(os.Environ(), "KUBECONFIG="+kubeconfigPath)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	output, err := cmd.CombinedOutput()
	return string(output), err
}

var _ = Describe("DynamicIPPool target synchronization", Ordered, func() {
	const (
		prefixName     = "e2e-isp-ipv6"
		poolName       = "e2e-public-v6-lb-pool"
		ciliumPoolName = "e2e-cilium-pool"
		parentPrefix   = "240b:10:abcd:1200::/56"
		expectedSubnet = "240b:10:abcd:12f1::/64"
	)

	BeforeAll(func() {
		_, err := kubectlInput(dynamicPrefixManifest, "apply", "--server-side", "-f", "-")
		Expect(err).NotTo(HaveOccurred())

		// A real host observation is not reproducible in CI, so seed the
		// status the same way the DynamicPrefix controller would.
		Eventually(func() error {
			_, err := kubectl(
				"patch", "dynamicprefix", prefixName,
				"--subresource=status", "--type=merge",
				"-p", `{"status":{"currentPrefix":"`+parentPrefix+`"}}`,
			)
			return err
		}, time.Minute, time.Second).Should(Succeed())
	})

	AfterAll(func() {
		_, _ = kubectl("delete", "dynamicippool", poolName, "--ignore-not-found")
		_, _ = kubectl("delete", "dynamicprefix", prefixName, "--ignore-not-found")
		_, _ = kubectl("delete", "ciliumloadbalancerippools.cilium.io", ciliumPoolName, "--ignore-not-found")
	})

	It("creates the Cilium pool with the derived subnet and an owner reference", func() {
		_, err := kubectlInput(dynamicIPPoolManifest, "apply", "--server-side", "-f", "-")
		Expect(err).NotTo(HaveOccurred())

		Eventually(func() (string, error) {
			return kubectl("get", "ciliumloadbalancerippools.cilium.io", ciliumPoolName, "-o", "jsonpath={.spec.blocks[0].cidr}")
		}, 2*time.Minute, time.Second).Should(Equal(expectedSubnet))

		owner, err := kubectl("get", "ciliumloadbalancerippools.cilium.io", ciliumPoolName,
			"-o", "jsonpath={.metadata.ownerReferences[0].kind}/{.metadata.ownerReferences[0].controller}")
		Expect(err).NotTo(HaveOccurred())
		Expect(owner).To(Equal("DynamicIPPool/true"))

		Eventually(func() (string, error) {
			return kubectl("get", "dynamicippool", poolName, "-o", "jsonpath={.status.activeBlocks[0]}")
		}, time.Minute, time.Second).Should(Equal(expectedSubnet))

		ready, err := kubectl("get", "dynamicippool", poolName,
			"-o", `jsonpath={.status.conditions[?(@.type=='Ready')].status}`)
		Expect(err).NotTo(HaveOccurred())
		Expect(ready).To(Equal("True"))
	})

	It("garbage collects the target when the DynamicIPPool is deleted", func() {
		_, err := kubectl("delete", "dynamicippool", poolName)
		Expect(err).NotTo(HaveOccurred())

		Eventually(func() error {
			_, err := kubectl("get", "ciliumloadbalancerippools.cilium.io", ciliumPoolName)
			return err
		}, 2*time.Minute, time.Second).Should(HaveOccurred())
	})
})
