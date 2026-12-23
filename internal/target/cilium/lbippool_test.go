// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package cilium

import (
	"context"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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

func TestLBIPPoolAdapterReconcile(t *testing.T) {
	scheme := testScheme(t)
	owner := testOwner()
	c := testClient(t, scheme, owner)

	wantSelector := &metav1.LabelSelector{
		MatchLabels: map[string]string{"app": "ingress"},
		MatchExpressions: []metav1.LabelSelectorRequirement{{
			Key:      "tier",
			Operator: metav1.LabelSelectorOpIn,
			Values:   []string{"frontend"},
		}},
	}
	adapter := &LBIPPoolAdapter{Spec: v1alpha1.TargetSpec{
		Provider: v1alpha1.TargetProviderCiliumLBIPPool,
		Name:     "lb-pool",
		CiliumLoadBalancerIPPool: &v1alpha1.CiliumLBIPPoolConfig{
			AllowFirstLastIPs: "Yes",
			Disabled:          true,
			ServiceSelector:   wantSelector,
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
	first := getUnstructured(t, c, "cilium.io/v2", "CiliumLoadBalancerIPPool", "", "lb-pool")

	if err := adapter.Reconcile(ctx, c, owner, blocks); err != nil {
		t.Fatalf("second Reconcile: %v", err)
	}
	obj := getUnstructured(t, c, "cilium.io/v2", "CiliumLoadBalancerIPPool", "", "lb-pool")

	if !reflect.DeepEqual(first.Object["spec"], obj.Object["spec"]) {
		t.Errorf("spec changed after second Reconcile:\nfirst:  %#v\nsecond: %#v", first.Object["spec"], obj.Object["spec"])
	}
	if !reflect.DeepEqual(first.GetOwnerReferences(), obj.GetOwnerReferences()) {
		t.Errorf("ownerReferences changed after second Reconcile:\nfirst:  %#v\nsecond: %#v", first.GetOwnerReferences(), obj.GetOwnerReferences())
	}
	if items := listUnstructured(t, c, "cilium.io/v2", "CiliumLoadBalancerIPPoolList"); len(items) != 1 {
		t.Errorf("CiliumLoadBalancerIPPool count = %d, want 1", len(items))
	}

	if got := obj.GetAPIVersion(); got != "cilium.io/v2" {
		t.Errorf("apiVersion = %q, want %q", got, "cilium.io/v2")
	}
	if got := obj.GetKind(); got != "CiliumLoadBalancerIPPool" {
		t.Errorf("kind = %q, want %q", got, "CiliumLoadBalancerIPPool")
	}
	if got := obj.GetName(); got != "lb-pool" {
		t.Errorf("name = %q, want %q", got, "lb-pool")
	}
	if got := obj.GetNamespace(); got != "" {
		t.Errorf("namespace = %q, want empty for a cluster-scoped resource", got)
	}

	wantBlocks := []any{
		map[string]any{"cidr": "2001:db8:1::/64"},
		map[string]any{"start": "2001:db8:2::1", "stop": "2001:db8:2::ff"},
	}
	gotBlocks, found, err := unstructured.NestedSlice(obj.Object, "spec", "blocks")
	if err != nil || !found {
		t.Fatalf("spec.blocks not found: found=%v err=%v", found, err)
	}
	if !reflect.DeepEqual(gotBlocks, wantBlocks) {
		t.Errorf("spec.blocks = %#v, want %#v", gotBlocks, wantBlocks)
	}

	if got, _, _ := unstructured.NestedString(obj.Object, "spec", "allowFirstLastIPs"); got != "Yes" {
		t.Errorf("spec.allowFirstLastIPs = %q, want %q", got, "Yes")
	}
	if got, _, _ := unstructured.NestedBool(obj.Object, "spec", "disabled"); !got {
		t.Errorf("spec.disabled = %v, want true", got)
	}
	selectorMap, found, err := unstructured.NestedMap(obj.Object, "spec", "serviceSelector")
	if err != nil || !found {
		t.Fatalf("spec.serviceSelector not found: found=%v err=%v", found, err)
	}
	var gotSelector metav1.LabelSelector
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(selectorMap, &gotSelector); err != nil {
		t.Fatalf("convert serviceSelector: %v", err)
	}
	if !reflect.DeepEqual(gotSelector, *wantSelector) {
		t.Errorf("spec.serviceSelector = %#v, want %#v", gotSelector, *wantSelector)
	}

	assertOwnerReference(t, obj, owner)
}

func TestLBIPPoolAdapterDefaults(t *testing.T) {
	scheme := testScheme(t)
	owner := testOwner()
	c := testClient(t, scheme, owner)

	adapter := &LBIPPoolAdapter{Spec: v1alpha1.TargetSpec{
		Provider: v1alpha1.TargetProviderCiliumLBIPPool,
	}}
	if err := adapter.Reconcile(context.Background(), c, owner, []domain.IPBlock{cidrBlock("2001:db8:1::/64")}); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	obj := getUnstructured(t, c, "cilium.io/v2", "CiliumLoadBalancerIPPool", "", owner.Name)
	spec, found, err := unstructured.NestedMap(obj.Object, "spec")
	if err != nil || !found {
		t.Fatalf("spec not found: found=%v err=%v", found, err)
	}
	want := map[string]any{
		"blocks": []any{map[string]any{"cidr": "2001:db8:1::/64"}},
	}
	if !reflect.DeepEqual(spec, want) {
		t.Errorf("spec = %#v, want %#v (optional fields must be omitted)", spec, want)
	}
	assertOwnerReference(t, obj, owner)
}

func TestCIDRGroupAdapterReconcile(t *testing.T) {
	scheme := testScheme(t)
	owner := testOwner()
	c := testClient(t, scheme, owner)

	adapter := &CIDRGroupAdapter{Spec: v1alpha1.TargetSpec{
		Provider: v1alpha1.TargetProviderCiliumCIDRGroup,
		Name:     "cidr-group",
	}}
	blocks := []domain.IPBlock{
		cidrBlock("2001:db8:10::/64"),
		cidrBlock("2001:db8:11::/64"),
	}

	ctx := context.Background()
	if err := adapter.Reconcile(ctx, c, owner, blocks); err != nil {
		t.Fatalf("first Reconcile: %v", err)
	}
	first := getUnstructured(t, c, "cilium.io/v2", "CiliumCIDRGroup", "", "cidr-group")

	if err := adapter.Reconcile(ctx, c, owner, blocks); err != nil {
		t.Fatalf("second Reconcile: %v", err)
	}
	obj := getUnstructured(t, c, "cilium.io/v2", "CiliumCIDRGroup", "", "cidr-group")

	if !reflect.DeepEqual(first.Object["spec"], obj.Object["spec"]) {
		t.Errorf("spec changed after second Reconcile:\nfirst:  %#v\nsecond: %#v", first.Object["spec"], obj.Object["spec"])
	}
	if items := listUnstructured(t, c, "cilium.io/v2", "CiliumCIDRGroupList"); len(items) != 1 {
		t.Errorf("CiliumCIDRGroup count = %d, want 1", len(items))
	}

	if got := obj.GetAPIVersion(); got != "cilium.io/v2" {
		t.Errorf("apiVersion = %q, want %q", got, "cilium.io/v2")
	}
	if got := obj.GetKind(); got != "CiliumCIDRGroup" {
		t.Errorf("kind = %q, want %q", got, "CiliumCIDRGroup")
	}
	if got := obj.GetName(); got != "cidr-group" {
		t.Errorf("name = %q, want %q", got, "cidr-group")
	}
	if got := obj.GetNamespace(); got != "" {
		t.Errorf("namespace = %q, want empty for a cluster-scoped resource", got)
	}

	wantCIDRs := []string{"2001:db8:10::/64", "2001:db8:11::/64"}
	gotCIDRs, found, err := unstructured.NestedStringSlice(obj.Object, "spec", "externalCIDRs")
	if err != nil || !found {
		t.Fatalf("spec.externalCIDRs not found: found=%v err=%v", found, err)
	}
	if !reflect.DeepEqual(gotCIDRs, wantCIDRs) {
		t.Errorf("spec.externalCIDRs = %#v, want %#v", gotCIDRs, wantCIDRs)
	}

	assertOwnerReference(t, obj, owner)
}

func TestCIDRGroupAdapterRejectsAddressRange(t *testing.T) {
	scheme := testScheme(t)
	owner := testOwner()
	c := testClient(t, scheme, owner)

	adapter := &CIDRGroupAdapter{Spec: v1alpha1.TargetSpec{
		Provider: v1alpha1.TargetProviderCiliumCIDRGroup,
		Name:     "cidr-group",
	}}
	err := adapter.Reconcile(context.Background(), c, owner, []domain.IPBlock{
		rangeBlock("2001:db8:2::1", "2001:db8:2::ff"),
	})
	if err == nil {
		t.Fatal("Reconcile returned nil error for an address range, want an error")
	}
	if !strings.Contains(err.Error(), "address range") {
		t.Errorf("error = %q, want it to mention that address ranges are unsupported", err)
	}

	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion("cilium.io/v2")
	obj.SetKind("CiliumCIDRGroup")
	getErr := c.Get(context.Background(), client.ObjectKey{Name: "cidr-group"}, obj)
	if !apierrors.IsNotFound(getErr) {
		t.Errorf("get CiliumCIDRGroup after failed Reconcile = %v, want NotFound", getErr)
	}
}
