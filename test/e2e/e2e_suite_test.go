//go:build e2e

// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var (
	ctx            context.Context
	cancel         context.CancelFunc
	repoRoot       string
	kubeconfigPath string
	tempDir        string
	managerProcess *os.Process
)

// TestE2E runs the e2e suite against the Kind cluster named by KIND_CLUSTER.
func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "IPv6 prefix operator e2e suite")
}

var _ = BeforeSuite(func() {
	cluster := os.Getenv("KIND_CLUSTER")
	if cluster == "" {
		cluster = "ipv6-prefix-operator-e2e"
	}

	var err error
	repoRoot, err = filepath.Abs("../..")
	Expect(err).NotTo(HaveOccurred())

	tempDir, err = os.MkdirTemp("", "ipv6-prefix-operator-e2e-")
	Expect(err).NotTo(HaveOccurred())

	kubeconfig, err := exec.Command("kind", "get", "kubeconfig", "--name", cluster).Output()
	Expect(err).NotTo(HaveOccurred(), "Kind cluster %q must exist (run mise run setup-test-e2e)", cluster)
	kubeconfigPath = filepath.Join(tempDir, "kubeconfig")
	Expect(os.WriteFile(kubeconfigPath, kubeconfig, 0o600)).To(Succeed())

	ctx, cancel = context.WithCancel(context.Background())

	_, err = kubectl("apply", "--server-side", "-f", filepath.Join(repoRoot, "config", "crd", "bases"))
	Expect(err).NotTo(HaveOccurred(), "install operator CRDs")
	_, err = kubectlInput(ciliumCRDManifest, "apply", "--server-side", "-f", "-")
	Expect(err).NotTo(HaveOccurred(), "install the CiliumLoadBalancerIPPool CRD")

	managerBinary := filepath.Join(tempDir, "manager")
	build := exec.CommandContext(ctx, "go", "build", "-o", managerBinary, "./cmd/main.go")
	build.Dir = repoRoot
	output, err := build.CombinedOutput()
	Expect(err).NotTo(HaveOccurred(), "build manager: %s", output)

	manager := exec.CommandContext(ctx, managerBinary,
		"--leader-elect=false",
		"--health-probe-bind-address=:18081",
		"--log-level=debug",
		"--log-type=text",
	)
	manager.Dir = repoRoot
	manager.Env = append(os.Environ(),
		"KUBECONFIG="+kubeconfigPath,
		"OTEL_METRICS_EXPORTER=none",
	)
	manager.Stdout = GinkgoWriter
	manager.Stderr = GinkgoWriter
	Expect(manager.Start()).To(Succeed())
	managerProcess = manager.Process

	Eventually(func() error {
		resp, err := http.Get("http://127.0.0.1:18081/readyz") //nolint:noctx // bounded by Eventually
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("readyz returned %d", resp.StatusCode)
		}
		return nil
	}, 2*time.Minute, time.Second).Should(Succeed(), "manager must become ready")
})

var _ = AfterSuite(func() {
	if managerProcess != nil {
		_ = managerProcess.Kill()
		_, _ = managerProcess.Wait()
	}
	if cancel != nil {
		cancel()
	}
	if tempDir != "" {
		_ = os.RemoveAll(tempDir)
	}
})
