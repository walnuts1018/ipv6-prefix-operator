// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

// Package target generates and applies the CNI or load balancer resources
// owned by a DynamicIPPool.
package target

import (
	"context"
	"fmt"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/domain"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/target/cilium"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/target/gateway"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/target/metallb"
)

// FieldManagerName is the Server-Side Apply field manager used for every
// target resource.
const FieldManagerName = "ipv6-prefix-operator"

// Adapter reconciles derived blocks into one target resource.
type Adapter interface {
	// Reconcile applies blocks to the target resource. The target resource is
	// owned by owner so Kubernetes garbage collection removes it when the
	// DynamicIPPool is deleted.
	Reconcile(ctx context.Context, c client.Client, owner *v1alpha1.DynamicIPPool, blocks []domain.IPBlock) error
}

// NewAdapter returns the adapter for the configured target provider.
func NewAdapter(spec v1alpha1.TargetSpec) (Adapter, error) {
	switch spec.Provider {
	case v1alpha1.TargetProviderCiliumLBIPPool:
		return &cilium.LBIPPoolAdapter{Spec: spec}, nil
	case v1alpha1.TargetProviderCiliumCIDRGroup:
		return &cilium.CIDRGroupAdapter{Spec: spec}, nil
	case v1alpha1.TargetProviderMetalLBIPPool:
		return &metallb.IPAddressPoolAdapter{Spec: spec}, nil
	case v1alpha1.TargetProviderGatewayAnnotation:
		return &gateway.AnnotationAdapter{Spec: spec}, nil
	default:
		return nil, fmt.Errorf("unsupported target provider %q", spec.Provider)
	}
}

// TargetName returns the target resource name, defaulting to the
// DynamicIPPool name.
func TargetName(spec v1alpha1.TargetSpec, owner *v1alpha1.DynamicIPPool) string {
	if spec.Name != "" {
		return spec.Name
	}
	return owner.Name
}
