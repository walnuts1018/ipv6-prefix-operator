// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

// Package cilium applies derived address blocks to Cilium resources.
package cilium

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/domain"
)

// defaultFieldManager is the Server-Side Apply field manager used when an
// adapter's FieldManager is empty. target.FieldManagerName holds the same
// value, but this package cannot import target because target imports it.
const defaultFieldManager = "ipv6-prefix-operator"

// LBIPPoolAdapter reconciles derived blocks into a CiliumLoadBalancerIPPool.
type LBIPPoolAdapter struct {
	Spec v1alpha1.TargetSpec
	// FieldManager overrides the Server-Side Apply field manager. Empty means
	// defaultFieldManager.
	FieldManager string
}

// Reconcile applies blocks to the CiliumLoadBalancerIPPool selected by Spec.
func (a *LBIPPoolAdapter) Reconcile(ctx context.Context, c client.Client, owner *v1alpha1.DynamicIPPool, blocks []domain.IPBlock) error {
	blockEntries, err := lbipPoolBlocks(blocks)
	if err != nil {
		return err
	}

	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion("cilium.io/v2")
	obj.SetKind("CiliumLoadBalancerIPPool")
	obj.SetName(targetName(a.Spec, owner))

	spec := map[string]any{"blocks": blockEntries}
	if cfg := a.Spec.CiliumLoadBalancerIPPool; cfg != nil {
		if cfg.AllowFirstLastIPs != "" {
			spec["allowFirstLastIPs"] = cfg.AllowFirstLastIPs
		}
		spec["disabled"] = cfg.Disabled
		if cfg.ServiceSelector != nil {
			selector, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cfg.ServiceSelector)
			if err != nil {
				return fmt.Errorf("convert service selector for %s %q: %w", obj.GetKind(), obj.GetName(), err)
			}
			spec["serviceSelector"] = selector
		}
	}
	if err := unstructured.SetNestedMap(obj.Object, spec, "spec"); err != nil {
		return fmt.Errorf("set spec on %s %q: %w", obj.GetKind(), obj.GetName(), err)
	}
	return applyObject(ctx, c, owner, obj, fieldManager(a.FieldManager))
}

// lbipPoolBlocks converts domain blocks into CiliumLoadBalancerIPPool block
// entries. CiliumLoadBalancerIPPool accepts both CIDR blocks and start/stop
// ranges, unlike CiliumCIDRGroup.
func lbipPoolBlocks(blocks []domain.IPBlock) ([]any, error) {
	entries := make([]any, 0, len(blocks))
	for _, block := range blocks {
		switch {
		case block.CIDR != nil:
			entries = append(entries, map[string]any{"cidr": block.CIDR.String()})
		case block.Start != nil && block.Stop != nil:
			entries = append(entries, map[string]any{"start": block.Start.String(), "stop": block.Stop.String()})
		default:
			return nil, fmt.Errorf("block is neither a CIDR nor an address range: %+v", block)
		}
	}
	return entries, nil
}

// targetName returns the target resource name, defaulting to the owner name.
// It mirrors target.TargetName, which cannot be imported here because the
// target package imports this one.
func targetName(spec v1alpha1.TargetSpec, owner *v1alpha1.DynamicIPPool) string {
	if spec.Name != "" {
		return spec.Name
	}
	return owner.Name
}

// fieldManager returns override when set, otherwise defaultFieldManager.
func fieldManager(override string) string {
	if override != "" {
		return override
	}
	return defaultFieldManager
}

// applyObject makes owner the controller of obj and applies obj with
// Server-Side Apply. The controller reference lets Kubernetes garbage collect
// the target resource when the DynamicIPPool is deleted.
func applyObject(ctx context.Context, c client.Client, owner *v1alpha1.DynamicIPPool, obj *unstructured.Unstructured, manager string) error {
	if err := controllerutil.SetControllerReference(owner, obj, c.Scheme()); err != nil {
		return fmt.Errorf("set controller reference on %s %q: %w", obj.GetKind(), obj.GetName(), err)
	}
	if err := c.Apply(ctx, client.ApplyConfigurationFromUnstructured(obj), client.FieldOwner(manager), client.ForceOwnership); err != nil {
		return fmt.Errorf("apply %s %q: %w", obj.GetKind(), obj.GetName(), err)
	}
	return nil
}
