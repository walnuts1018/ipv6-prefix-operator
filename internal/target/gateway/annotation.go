// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

// Package gateway synchronizes derived IPv6 addresses into Gateway API
// annotations without taking ownership of the Gateway resource.
package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/domain"
)

const defaultFieldManager = "ipv6-prefix-operator"

// AnnotationAdapter updates a single annotation on a Gateway API Gateway with
// optional static targets followed by derived IPv6 addresses.
type AnnotationAdapter struct {
	Spec v1alpha1.TargetSpec
	// FieldManager overrides the Server-Side Apply field manager. Empty means
	// defaultFieldManager.
	FieldManager string
}

// Reconcile writes the derived targets to the configured Gateway annotation.
// It intentionally does not set a controller reference because the Gateway is
// managed by another owner (such as Argo CD).
func (a *AnnotationAdapter) Reconcile(ctx context.Context, c client.Client, owner *v1alpha1.DynamicIPPool, blocks []domain.IPBlock) error {
	cfg := a.Spec.GatewayAnnotation
	if cfg == nil || cfg.Key == "" {
		return errors.New("gatewayAnnotation.key is required")
	}
	if a.Spec.Namespace == "" {
		return errors.New("target.namespace is required for GatewayAnnotation")
	}

	value, err := buildAnnotationValue(cfg, blocks)
	if err != nil {
		return err
	}

	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion("gateway.networking.k8s.io/v1")
	obj.SetKind("Gateway")
	obj.SetNamespace(a.Spec.Namespace)
	obj.SetName(targetName(a.Spec, owner))
	obj.SetAnnotations(map[string]string{cfg.Key: value})

	manager := a.FieldManager
	if manager == "" {
		manager = defaultFieldManager
	}
	if err := c.Apply(ctx, client.ApplyConfigurationFromUnstructured(obj), client.FieldOwner(manager), client.ForceOwnership); err != nil {
		return fmt.Errorf("apply Gateway annotation %s/%s: %w", obj.GetNamespace(), obj.GetName(), err)
	}
	return nil
}

func buildAnnotationValue(cfg *v1alpha1.GatewayAnnotationConfig, blocks []domain.IPBlock) (string, error) {
	var offset *netip.Addr
	if cfg.HostOffset != "" {
		addr, err := netip.ParseAddr(cfg.HostOffset)
		if err != nil || !addr.Is6() || addr.Is4In6() {
			return "", fmt.Errorf("invalid gatewayAnnotation.hostOffset %q", cfg.HostOffset)
		}
		offset = &addr
	}

	targets := make([]string, 0, len(cfg.StaticTargets)+len(blocks))
	seen := make(map[string]struct{}, len(cfg.StaticTargets)+len(blocks))
	appendUnique := func(raw string) {
		v := strings.TrimSpace(raw)
		if v == "" {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		targets = append(targets, v)
	}

	for _, t := range cfg.StaticTargets {
		appendUnique(t)
	}
	for _, block := range blocks {
		addr, err := blockAddress(block, offset)
		if err != nil {
			return "", err
		}
		appendUnique(addr.String())
	}
	return strings.Join(targets, ","), nil
}

func blockAddress(block domain.IPBlock, offset *netip.Addr) (netip.Addr, error) {
	switch {
	case block.CIDR != nil:
		if offset == nil {
			return block.CIDR.Masked().Addr(), nil
		}
		derived, err := domain.DeriveRange(*block.CIDR, *offset, *offset)
		if err != nil {
			return netip.Addr{}, fmt.Errorf("apply hostOffset %s to %s: %w", *offset, *block.CIDR, err)
		}
		return *derived.Start, nil
	case block.Start != nil && block.Stop != nil:
		if block.Start.Compare(*block.Stop) != 0 {
			return netip.Addr{}, fmt.Errorf("addressRange block %s must represent a single address for GatewayAnnotation", block)
		}
		return *block.Start, nil
	default:
		return netip.Addr{}, fmt.Errorf("block is neither a CIDR nor an address range: %+v", block)
	}
}

func targetName(spec v1alpha1.TargetSpec, owner *v1alpha1.DynamicIPPool) string {
	if spec.Name != "" {
		return spec.Name
	}
	return owner.Name
}
