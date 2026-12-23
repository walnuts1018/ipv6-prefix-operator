// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package controller

import (
	"context"
	"reflect"
	"slices"
	"sort"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/conditions"
)

// newReadyDynamicPrefix returns a DynamicPrefix whose status already serves
// prefix, as the DynamicPrefix controller would have left it.
func newReadyDynamicPrefix(name, prefix string) *v1alpha1.DynamicPrefix {
	return newDynamicPrefix(name, func(dp *v1alpha1.DynamicPrefix) {
		dp.Status.CurrentPrefix = prefix
	})
}

// newCiliumLBIPPool returns a DynamicIPPool that derives a /64 from the
// referenced DynamicPrefix and applies it to a CiliumLoadBalancerIPPool.
func newCiliumLBIPPool(name, prefixRef string) *v1alpha1.DynamicIPPool {
	return newDynamicIPPool(name, func(pool *v1alpha1.DynamicIPPool) {
		pool.Spec.PrefixRef = v1alpha1.PrefixReference{Name: prefixRef}
		pool.Spec.Derivation = v1alpha1.DerivationSpec{
			Subnet: &v1alpha1.SubnetDerivation{SubnetID: 0xf1, PrefixLength: 64},
		}
		pool.Spec.Target = v1alpha1.TargetSpec{Provider: v1alpha1.TargetProviderCiliumLBIPPool}
	})
}

func ctxRequest(name string) ctrl.Request {
	return ctrl.Request{Name: name}
}

func TestDynamicIPPoolReconcileAppliesCiliumLBIPPool(t *testing.T) {
	scheme := testScheme(t)
	dp := newReadyDynamicPrefix("dp", "240b:10:abcd:1200::/56")
	pool := newCiliumLBIPPool("pool", dp.Name)
	c := testClient(t, scheme, dp, pool)
	r := &DynamicIPPoolReconciler{Client: c, Scheme: scheme}

	if _, err := r.Reconcile(context.Background(), ctxRequest(pool.Name)); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	obj := getUnstructured(t, c, "cilium.io/v2", "CiliumLoadBalancerIPPool", "", pool.Name)
	blocks, found, err := unstructured.NestedSlice(obj.Object, "spec", "blocks")
	if err != nil || !found {
		t.Fatalf("spec.blocks not found: found=%v err=%v", found, err)
	}
	wantBlocks := []any{map[string]any{"cidr": "240b:10:abcd:12f1::/64"}}
	if !reflect.DeepEqual(blocks, wantBlocks) {
		t.Errorf("spec.blocks = %#v, want %#v", blocks, wantBlocks)
	}
	assertControllerReference(t, obj, pool)

	got := getDynamicIPPool(t, c, pool.Name)
	wantActive := []string{"240b:10:abcd:12f1::/64"}
	if !slices.Equal(got.Status.ActiveBlocks, wantActive) {
		t.Errorf("status.activeBlocks = %v, want %v", got.Status.ActiveBlocks, wantActive)
	}
	if !hasCondition(got.Status.Conditions, conditions.TypeSynced, metav1.ConditionTrue, conditions.ReasonApplied) {
		t.Errorf("Synced condition = %+v, want True/%s", got.Status.Conditions, conditions.ReasonApplied)
	}
	if !hasCondition(got.Status.Conditions, conditions.TypeReady, metav1.ConditionTrue, conditions.ReasonReady) {
		t.Errorf("Ready condition = %+v, want True/%s", got.Status.Conditions, conditions.ReasonReady)
	}
}

func TestDynamicIPPoolReconcileIsIdempotent(t *testing.T) {
	scheme := testScheme(t)
	dp := newReadyDynamicPrefix("dp", "240b:10:abcd:1200::/56")
	pool := newCiliumLBIPPool("pool", dp.Name)
	c := testClient(t, scheme, dp, pool)
	r := &DynamicIPPoolReconciler{Client: c, Scheme: scheme}

	if _, err := r.Reconcile(context.Background(), ctxRequest(pool.Name)); err != nil {
		t.Fatalf("first Reconcile: %v", err)
	}
	first := getUnstructured(t, c, "cilium.io/v2", "CiliumLoadBalancerIPPool", "", pool.Name)

	if _, err := r.Reconcile(context.Background(), ctxRequest(pool.Name)); err != nil {
		t.Fatalf("second Reconcile: %v", err)
	}
	second := getUnstructured(t, c, "cilium.io/v2", "CiliumLoadBalancerIPPool", "", pool.Name)

	if !reflect.DeepEqual(first.Object["spec"], second.Object["spec"]) {
		t.Errorf("spec changed after the second Reconcile:\nfirst:  %#v\nsecond: %#v", first.Object["spec"], second.Object["spec"])
	}
	if !reflect.DeepEqual(first.GetOwnerReferences(), second.GetOwnerReferences()) {
		t.Errorf("ownerReferences changed after the second Reconcile:\nfirst:  %#v\nsecond: %#v", first.GetOwnerReferences(), second.GetOwnerReferences())
	}
	if items := listUnstructured(t, c, "cilium.io/v2", "CiliumLoadBalancerIPPoolList"); len(items) != 1 {
		t.Errorf("CiliumLoadBalancerIPPool count = %d, want 1", len(items))
	}
}

func TestDynamicIPPoolReconcileOrdersAndDeduplicatesBlocks(t *testing.T) {
	scheme := testScheme(t)
	dp := newReadyDynamicPrefix("dp", "240b:10:abcd:1200::/56")
	dp.Status.DrainingPrefixes = []v1alpha1.DrainingPrefix{
		{Prefix: "240b:10:abcd:1300::/56"},
		{Prefix: "240b:10:abcd:1200::/56"},
		{Prefix: "240b:10:abcd:1400::/56"},
	}
	pool := newCiliumLBIPPool("pool", dp.Name)
	c := testClient(t, scheme, dp, pool)
	r := &DynamicIPPoolReconciler{Client: c, Scheme: scheme}

	if _, err := r.Reconcile(context.Background(), ctxRequest(pool.Name)); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	got := getDynamicIPPool(t, c, pool.Name)
	want := []string{
		"240b:10:abcd:12f1::/64",
		"240b:10:abcd:13f1::/64",
		"240b:10:abcd:14f1::/64",
	}
	if !slices.Equal(got.Status.ActiveBlocks, want) {
		t.Errorf("status.activeBlocks = %v, want %v", got.Status.ActiveBlocks, want)
	}
}

func TestDynamicIPPoolReconcileReportsPrefixNotReady(t *testing.T) {
	tests := []struct {
		name string
		dp   *v1alpha1.DynamicPrefix
	}{
		{name: "referenced DynamicPrefix does not exist", dp: nil},
		{name: "referenced DynamicPrefix has no current prefix", dp: newDynamicPrefix("dp")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := testScheme(t)
			pool := newCiliumLBIPPool("pool", "dp")
			objects := []client.Object{pool}
			if tt.dp != nil {
				objects = append(objects, tt.dp)
			}
			c := testClient(t, scheme, objects...)
			r := &DynamicIPPoolReconciler{Client: c, Scheme: scheme}

			if _, err := r.Reconcile(context.Background(), ctxRequest(pool.Name)); err != nil {
				t.Fatalf("Reconcile: %v", err)
			}

			obj := &unstructured.Unstructured{}
			obj.SetAPIVersion("cilium.io/v2")
			obj.SetKind("CiliumLoadBalancerIPPool")
			if err := c.Get(context.Background(), client.ObjectKey{Name: pool.Name}, obj); !apierrors.IsNotFound(err) {
				t.Errorf("get CiliumLoadBalancerIPPool = %v, want NotFound", err)
			}

			got := getDynamicIPPool(t, c, pool.Name)
			if !hasCondition(got.Status.Conditions, conditions.TypeSynced, metav1.ConditionFalse, conditions.ReasonPrefixNotReady) {
				t.Errorf("Synced condition = %+v, want False/%s", got.Status.Conditions, conditions.ReasonPrefixNotReady)
			}
			if !hasCondition(got.Status.Conditions, conditions.TypeReady, metav1.ConditionFalse, conditions.ReasonPrefixNotReady) {
				t.Errorf("Ready condition = %+v, want False/%s", got.Status.Conditions, conditions.ReasonPrefixNotReady)
			}
		})
	}
}

func TestDynamicIPPoolReconcileReportsDerivationError(t *testing.T) {
	scheme := testScheme(t)
	dp := newReadyDynamicPrefix("dp", "240b:10:abcd:1200::/56")
	pool := newDynamicIPPool("pool", func(pool *v1alpha1.DynamicIPPool) {
		pool.Spec.PrefixRef = v1alpha1.PrefixReference{Name: dp.Name}
		pool.Spec.Derivation = v1alpha1.DerivationSpec{
			AddressRange: &v1alpha1.AddressRangeDerivation{StartOffset: "1::", StopOffset: "::ffff"},
		}
		pool.Spec.Target = v1alpha1.TargetSpec{Provider: v1alpha1.TargetProviderCiliumLBIPPool}
	})
	c := testClient(t, scheme, dp, pool)
	r := &DynamicIPPoolReconciler{Client: c, Scheme: scheme}

	if _, err := r.Reconcile(context.Background(), ctxRequest(pool.Name)); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion("cilium.io/v2")
	obj.SetKind("CiliumLoadBalancerIPPool")
	if err := c.Get(context.Background(), client.ObjectKey{Name: pool.Name}, obj); !apierrors.IsNotFound(err) {
		t.Errorf("get CiliumLoadBalancerIPPool = %v, want NotFound", err)
	}

	got := getDynamicIPPool(t, c, pool.Name)
	if !hasCondition(got.Status.Conditions, conditions.TypeSynced, metav1.ConditionFalse, conditions.ReasonDerivationError) {
		t.Errorf("Synced condition = %+v, want False/%s", got.Status.Conditions, conditions.ReasonDerivationError)
	}
}

func TestDynamicIPPoolReconcileCiliumCIDRGroup(t *testing.T) {
	t.Run("CIDR blocks are written to spec.externalCIDRs", func(t *testing.T) {
		scheme := testScheme(t)
		dp := newReadyDynamicPrefix("dp", "240b:10:abcd:1200::/56")
		pool := newDynamicIPPool("pool", func(pool *v1alpha1.DynamicIPPool) {
			pool.Spec.PrefixRef = v1alpha1.PrefixReference{Name: dp.Name}
			pool.Spec.Derivation = v1alpha1.DerivationSpec{
				Subnet: &v1alpha1.SubnetDerivation{SubnetID: 0xf1, PrefixLength: 64},
			}
			pool.Spec.Target = v1alpha1.TargetSpec{Provider: v1alpha1.TargetProviderCiliumCIDRGroup}
		})
		c := testClient(t, scheme, dp, pool)
		r := &DynamicIPPoolReconciler{Client: c, Scheme: scheme}

		if _, err := r.Reconcile(context.Background(), ctxRequest(pool.Name)); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}

		obj := getUnstructured(t, c, "cilium.io/v2", "CiliumCIDRGroup", "", pool.Name)
		cidrs, found, err := unstructured.NestedStringSlice(obj.Object, "spec", "externalCIDRs")
		if err != nil || !found {
			t.Fatalf("spec.externalCIDRs not found: found=%v err=%v", found, err)
		}
		want := []string{"240b:10:abcd:12f1::/64"}
		if !slices.Equal(cidrs, want) {
			t.Errorf("spec.externalCIDRs = %v, want %v", cidrs, want)
		}
	})

	t.Run("address range is reported as an error condition", func(t *testing.T) {
		scheme := testScheme(t)
		dp := newReadyDynamicPrefix("dp", "240b:10:abcd:1200::/56")
		pool := newDynamicIPPool("pool", func(pool *v1alpha1.DynamicIPPool) {
			pool.Spec.PrefixRef = v1alpha1.PrefixReference{Name: dp.Name}
			pool.Spec.Derivation = v1alpha1.DerivationSpec{
				AddressRange: &v1alpha1.AddressRangeDerivation{StartOffset: "::1", StopOffset: "::ffff"},
			}
			pool.Spec.Target = v1alpha1.TargetSpec{Provider: v1alpha1.TargetProviderCiliumCIDRGroup}
		})
		c := testClient(t, scheme, dp, pool)
		r := &DynamicIPPoolReconciler{Client: c, Scheme: scheme}

		if _, err := r.Reconcile(context.Background(), ctxRequest(pool.Name)); err == nil {
			t.Fatal("Reconcile returned nil error, want the CiliumCIDRGroup address range error")
		}

		obj := &unstructured.Unstructured{}
		obj.SetAPIVersion("cilium.io/v2")
		obj.SetKind("CiliumCIDRGroup")
		if err := c.Get(context.Background(), client.ObjectKey{Name: pool.Name}, obj); !apierrors.IsNotFound(err) {
			t.Errorf("get CiliumCIDRGroup = %v, want NotFound", err)
		}

		got := getDynamicIPPool(t, c, pool.Name)
		if !hasCondition(got.Status.Conditions, conditions.TypeSynced, metav1.ConditionFalse, conditions.ReasonTargetError) {
			t.Errorf("Synced condition = %+v, want False/%s", got.Status.Conditions, conditions.ReasonTargetError)
		}
	})
}

func TestDynamicIPPoolReconcileMetalLBAddressPool(t *testing.T) {
	scheme := testScheme(t)
	dp := newReadyDynamicPrefix("dp", "240b:10:abcd:1200::/56")
	pool := newDynamicIPPool("pool", func(pool *v1alpha1.DynamicIPPool) {
		pool.Spec.PrefixRef = v1alpha1.PrefixReference{Name: dp.Name}
		pool.Spec.Derivation = v1alpha1.DerivationSpec{
			AddressRange: &v1alpha1.AddressRangeDerivation{StartOffset: "::1", StopOffset: "::ffff"},
		}
		pool.Spec.Target = v1alpha1.TargetSpec{
			Provider:  v1alpha1.TargetProviderMetalLBIPPool,
			Namespace: "metallb-system",
		}
	})
	c := testClient(t, scheme, dp, pool)
	r := &DynamicIPPoolReconciler{Client: c, Scheme: scheme}

	if _, err := r.Reconcile(context.Background(), ctxRequest(pool.Name)); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	obj := getUnstructured(t, c, "metallb.io/v1beta1", "IPAddressPool", "metallb-system", pool.Name)
	if got := obj.GetNamespace(); got != "metallb-system" {
		t.Errorf("namespace = %q, want %q", got, "metallb-system")
	}
	addresses, found, err := unstructured.NestedStringSlice(obj.Object, "spec", "addresses")
	if err != nil || !found {
		t.Fatalf("spec.addresses not found: found=%v err=%v", found, err)
	}
	want := []string{"240b:10:abcd:1200::1-240b:10:abcd:1200::ffff"}
	if !slices.Equal(addresses, want) {
		t.Errorf("spec.addresses = %v, want %v", addresses, want)
	}
	assertControllerReference(t, obj, pool)
}

func TestMapDynamicPrefixToPoolsUsesPrefixRefIndex(t *testing.T) {
	scheme := testScheme(t)
	poolA := newDynamicIPPool("pool-a", func(pool *v1alpha1.DynamicIPPool) {
		pool.Spec.PrefixRef = v1alpha1.PrefixReference{Name: "dp-a"}
	})
	poolB := newDynamicIPPool("pool-b", func(pool *v1alpha1.DynamicIPPool) {
		pool.Spec.PrefixRef = v1alpha1.PrefixReference{Name: "dp-b"}
	})
	poolC := newDynamicIPPool("pool-c", func(pool *v1alpha1.DynamicIPPool) {
		pool.Spec.PrefixRef = v1alpha1.PrefixReference{Name: "dp-a"}
	})
	c := testClientBuilder(t, scheme, poolA, poolB, poolC).
		WithIndex(&v1alpha1.DynamicIPPool{}, IndexDynamicIPPoolPrefixRef, func(obj client.Object) []string {
			pool, ok := obj.(*v1alpha1.DynamicIPPool)
			if !ok || pool.Spec.PrefixRef.Name == "" {
				return nil
			}
			return []string{pool.Spec.PrefixRef.Name}
		}).
		Build()
	r := &DynamicIPPoolReconciler{Client: c, Scheme: scheme}

	requests := r.mapDynamicPrefixToPools(context.Background(), &v1alpha1.DynamicPrefix{
		Name: "dp-a",
	})

	names := make([]string, 0, len(requests))
	for _, request := range requests {
		names = append(names, request.Name)
	}
	sort.Strings(names)
	want := []string{"pool-a", "pool-c"}
	if !slices.Equal(names, want) {
		t.Errorf("mapped pool names = %v, want %v", names, want)
	}
}
