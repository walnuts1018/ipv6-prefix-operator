// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package cilium

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/domain"
)

// CIDRGroupAdapter reconciles derived blocks into a CiliumCIDRGroup.
type CIDRGroupAdapter struct {
	Spec v1alpha1.TargetSpec
	// FieldManager overrides the Server-Side Apply field manager. Empty means
	// defaultFieldManager.
	FieldManager string
}

// Reconcile applies blocks to the CiliumCIDRGroup selected by Spec.
func (a *CIDRGroupAdapter) Reconcile(ctx context.Context, c client.Client, owner *v1alpha1.DynamicIPPool, blocks []domain.IPBlock) error {
	cidrs := make([]any, 0, len(blocks))
	for _, block := range blocks {
		switch {
		case block.CIDR != nil:
			cidrs = append(cidrs, block.CIDR.String())
		case block.Start != nil && block.Stop != nil:
			return fmt.Errorf("CiliumCIDRGroup does not support address ranges, got %s", block)
		default:
			return fmt.Errorf("block is neither a CIDR nor an address range: %+v", block)
		}
	}

	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion("cilium.io/v2")
	obj.SetKind("CiliumCIDRGroup")
	obj.SetName(targetName(a.Spec, owner))
	if err := unstructured.SetNestedSlice(obj.Object, cidrs, "spec", "externalCIDRs"); err != nil {
		return fmt.Errorf("set spec on %s %q: %w", obj.GetKind(), obj.GetName(), err)
	}
	return applyObject(ctx, c, owner, obj, fieldManager(a.FieldManager))
}
