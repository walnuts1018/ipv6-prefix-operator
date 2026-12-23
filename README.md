# ipv6-prefix-operator

A router-independent Kubernetes operator that follows dynamic IPv6 prefixes
(DHCPv6-PD / SLAAC) and synchronizes CNI / load balancer IP pools declaratively.

The operator only consumes standard host network information (Linux Netlink or
ICMPv6 router advertisements) and only writes to the Kubernetes API. It never
talks to routers, so router configuration stays on the router.

## How it works

- `DynamicPrefix` observes a global unicast IPv6 prefix on a host interface and
  records it in `status`, together with a draining-aware history.
- `DynamicIPPool` derives address blocks from a `DynamicPrefix` and
  Server-Side Applies them into a target pool resource:
  - Cilium `CiliumLoadBalancerIPPool`
  - Cilium `CiliumCIDRGroup`
  - MetalLB `IPAddressPool`

When a prefix changes, the previous prefix stays active for `drainDuration`
while the new prefix is served, so existing load balancer addresses are not
removed abruptly. The operator requeues exactly at the expiry time of the
oldest draining prefix, without periodic polling.

## Installation

The Helm chart is published as an OCI artifact:

```sh
helm install ipv6-prefix-operator \
  oci://ghcr.io/walnuts1018/charts/ipv6-prefix-operator \
  --namespace ipv6-prefix-operator-system --create-namespace
```

The manager runs with `hostNetwork: true` because it observes the host network
namespace.

### Pod Security Admission

Because the pod uses `hostNetwork: true`, a namespace that enforces the
`restricted` or `baseline` Pod Security Standard will reject it. On clusters
with Pod Security Admission enabled (for example Talos Linux), label the
installation namespace as privileged:

```sh
kubectl label namespace ipv6-prefix-operator-system \
  pod-security.kubernetes.io/enforce=privileged
```

### RouterAdvertisement source

The default `Netlink` source needs no extra capabilities. The optional
`RouterAdvertisement` source opens an ICMPv6 socket and requires
`CAP_NET_RAW`. Enable it in the chart with:

```yaml
source:
  enableNetRaw: true
```

## Custom resources

```yaml
apiVersion: prefix.walnuts.dev/v1alpha1
kind: DynamicPrefix
metadata:
  name: isp-ipv6
spec:
  source:
    type: Netlink
    interface: eth0
    parentPrefixLength: 56
  transition:
    drainDuration: 10m
    maxDrainingPrefixes: 2
---
apiVersion: prefix.walnuts.dev/v1alpha1
kind: DynamicIPPool
metadata:
  name: public-v6-lb-pool
spec:
  prefixRef:
    name: isp-ipv6
  derivation:
    subnet:
      subnetID: 241
      prefixLength: 64
  target:
    provider: CiliumLoadBalancerIPPool
    ciliumLoadBalancerIPPool:
      allowFirstLastIPs: "No"
      serviceSelector:
        matchLabels:
          io.cilium/lb-ipam-pool: public-v6
```

`derivation` accepts exactly one of:

- `subnet`: carve the `subnetID`-th subnet of `prefixLength` bits out of the
  parent prefix.
- `addressRange`: OR host-bit `startOffset` / `stopOffset` onto the parent
  prefix.

`target.name` defaults to the `DynamicIPPool` name. `target.namespace` is
required only for `MetalLBIPAddressPool`.

## Development

Tasks are defined in `mise.toml` (there is no Makefile):

```sh
mise run generate        # deepcopy code
mise run manifests       # CRDs + RBAC, copied into the chart
mise run test            # unit and controller tests (-race)
mise run lint            # custom golangci-lint
mise run lint:chart      # helm lint + template
mise run build           # bin/manager
mise run test-e2e        # kind based e2e tests
```

## License

Apache-2.0
