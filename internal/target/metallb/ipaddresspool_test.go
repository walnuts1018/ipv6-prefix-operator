// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package metallb

import (
	"context"
	"net/netip"
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/domain"
)

func testScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatalf("add client-go scheme: %v", err)
	}
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add v1alpha1 scheme: %v", err)
	}
	return scheme
}

func testOwner() *v1alpha1.DynamicIPPool {
	return &v1alpha1.DynamicIPPool{
		Name: "pool",
		UID:  types.UID("pool-uid"),
	}
}

func testClient(t *testing.T, scheme *runtime.Scheme, objs ...client.Object) client.Client {
	t.Helper()
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

func cidrBlock(s string) domain.IPBlock {
	prefix := netip.MustParsePrefix(s)
	return domain.IPBlock{CIDR: &prefix}
}

func rangeBlock(start, stop string) domain.IPBlock {
	startAddr := netip.MustParseAddr(start)
	stopAddr := netip.MustParseAddr(stop)
	return domain.IPBlock{Start: &startAddr, Stop: &stopAddr}
}

func getUnstructured(t *testing.T, c client.Client, apiVersion, kind, namespace, name string) *unstructured.Unstructured {
	t.Helper()
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion(apiVersion)
	obj.SetKind(kind)
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: namespace, Name: name}, obj); err != nil {
		t.Fatalf("get %s %s/%s: %v", kind, namespace, name, err)
	}
	return obj
}

func listUnstructured(t *testing.T, c client.Client, apiVersion, kind string) []unstructured.Unstructured {
	t.Helper()
	list := &unstructured.UnstructuredList{}
	list.SetAPIVersion(apiVersion)
	list.SetKind(kind)
	if err := c.List(context.Background(), list); err != nil {
		t.Fatalf("list %s: %v", kind, err)
	}
	return list.Items
}

func assertOwnerReference(t *testing.T, obj *unstructured.Unstructured, owner *v1alpha1.DynamicIPPool) {
	t.Helper()
	refs := obj.GetOwnerReferences()
	if len(refs) != 1 {
		t.Fatalf("ownerReferences length = %d, want 1: %+v", len(refs), refs)
	}
	ref := refs[0]
	if ref.APIVersion != v1alpha1.GroupVersion.String() {
		t.Errorf("ownerReference.apiVersion = %q, want %q", ref.APIVersion, v1alpha1.GroupVersion.String())
	}
	if ref.Kind != "DynamicIPPool" {
		t.Errorf("ownerReference.kind = %q, want %q", ref.Kind, "DynamicIPPool")
	}
	if ref.Name != owner.Name {
		t.Errorf("ownerReference.name = %q, want %q", ref.Name, owner.Name)
	}
	if ref.UID != owner.UID {
		t.Errorf("ownerReference.uid = %q, want %q", ref.UID, owner.UID)
	}
	if ref.Controller == nil || !*ref.Controller {
		t.Errorf("ownerReference.controller = %v, want true", ref.Controller)
	}
}

func TestIPAddressPoolAdapterReconcile(t *testing.T) {
	scheme := testScheme(t)
	owner := testOwner()
	c := testClient(t, scheme, owner)

	autoAssign := false
	adapter := &IPAddressPoolAdapter{Spec: v1alpha1.TargetSpec{
		Provider:  v1alpha1.TargetProviderMetalLBIPPool,
		Name:      "metallb-pool",
		Namespace: "metallb-system",
		MetalLBIPAddressPool: &v1alpha1.MetalLBIPPoolConfig{
			AutoAssign:    &autoAssign,
			AvoidBuggyIPs: true,
		},
	}}
	blocks := []domain.IPBlock{
		cidrBlock("2001:db8:1::/64"),
		rangeBlock("2001:db8:2::1", "2001:db8:2::ff"),
	}

	ctx := context.Background()
	if err := adapter.Reconcile(ctx, c, owner, blocks); err != nil {
		t.Fatalf("first Reconcile: %v", err)
	}
	first := getUnstructured(t, c, "metallb.io/v1beta1", "IPAddressPool", "metallb-system", "metallb-pool")

	if err := adapter.Reconcile(ctx, c, owner, blocks); err != nil {
		t.Fatalf("second Reconcile: %v", err)
	}
	obj := getUnstructured(t, c, "metallb.io/v1beta1", "IPAddressPool", "metallb-system", "metallb-pool")

	if !reflect.DeepEqual(first.Object["spec"], obj.Object["spec"]) {
		t.Errorf("spec changed after second Reconcile:\nfirst:  %#v\nsecond: %#v", first.Object["spec"], obj.Object["spec"])
	}
	if !reflect.DeepEqual(first.GetOwnerReferences(), obj.GetOwnerReferences()) {
		t.Errorf("ownerReferences changed after second Reconcile:\nfirst:  %#v\nsecond: %#v", first.GetOwnerReferences(), obj.GetOwnerReferences())
	}
	if items := listUnstructured(t, c, "metallb.io/v1beta1", "IPAddressPoolList"); len(items) != 1 {
		t.Errorf("IPAddressPool count = %d, want 1", len(items))
	}

	if got := obj.GetAPIVersion(); got != "metallb.io/v1beta1" {
		t.Errorf("apiVersion = %q, want %q", got, "metallb.io/v1beta1")
	}
	if got := obj.GetKind(); got != "IPAddressPool" {
		t.Errorf("kind = %q, want %q", got, "IPAddressPool")
	}
	if got := obj.GetName(); got != "metallb-pool" {
		t.Errorf("name = %q, want %q", got, "metallb-pool")
	}
	if got := obj.GetNamespace(); got != "metallb-system" {
		t.Errorf("namespace = %q, want %q", got, "metallb-system")
	}

	wantAddresses := []string{"2001:db8:1::/64", "2001:db8:2::1-2001:db8:2::ff"}
	gotAddresses, found, err := unstructured.NestedStringSlice(obj.Object, "spec", "addresses")
	if err != nil || !found {
		t.Fatalf("spec.addresses not found: found=%v err=%v", found, err)
	}
	if !reflect.DeepEqual(gotAddresses, wantAddresses) {
		t.Errorf("spec.addresses = %#v, want %#v", gotAddresses, wantAddresses)
	}

	if got, found, _ := unstructured.NestedBool(obj.Object, "spec", "autoAssign"); !found || got {
		t.Errorf("spec.autoAssign = %v (found=%v), want false", got, found)
	}
	if got, _, _ := unstructured.NestedBool(obj.Object, "spec", "avoidBuggyIPs"); !got {
		t.Errorf("spec.avoidBuggyIPs = %v, want true", got)
	}

	assertOwnerReference(t, obj, owner)
}

func TestIPAddressPoolAdapterDefaults(t *testing.T) {
	scheme := testScheme(t)
	owner := testOwner()
	c := testClient(t, scheme, owner)

	adapter := &IPAddressPoolAdapter{Spec: v1alpha1.TargetSpec{
		Provider:  v1alpha1.TargetProviderMetalLBIPPool,
		Namespace: "metallb-system",
	}}
	if err := adapter.Reconcile(context.Background(), c, owner, []domain.IPBlock{cidrBlock("2001:db8:1::/64")}); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	obj := getUnstructured(t, c, "metallb.io/v1beta1", "IPAddressPool", "metallb-system", owner.Name)
	spec, found, err := unstructured.NestedMap(obj.Object, "spec")
	if err != nil || !found {
		t.Fatalf("spec not found: found=%v err=%v", found, err)
	}
	want := map[string]any{
		"addresses": []any{"2001:db8:1::/64"},
	}
	if !reflect.DeepEqual(spec, want) {
		t.Errorf("spec = %#v, want %#v (optional fields must be omitted)", spec, want)
	}
	assertOwnerReference(t, obj, owner)
}
