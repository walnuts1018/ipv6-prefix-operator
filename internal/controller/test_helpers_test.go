// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package controller

import (
	"context"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/source"
)

const (
	// testTimeout bounds every asynchronous wait so a broken watcher fails the
	// test instead of hanging it.
	testTimeout = 5 * time.Second
	// testTick is the poll interval of eventually.
	testTick = 5 * time.Millisecond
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

// testClientBuilder returns a builder with the status subresources the
// controllers patch enabled, so status updates behave like the real API
// server instead of being merged into the main resource.
func testClientBuilder(t *testing.T, scheme *runtime.Scheme, objs ...client.Object) *crfake.ClientBuilder {
	t.Helper()
	return crfake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&v1alpha1.DynamicPrefix{}, &v1alpha1.DynamicIPPool{}).
		WithObjects(objs...)
}

func testClient(t *testing.T, scheme *runtime.Scheme, objs ...client.Object) client.Client {
	t.Helper()
	return testClientBuilder(t, scheme, objs...).Build()
}

// eventually polls condition until it holds or testTimeout elapses. A ticker
// keeps fast conditions fast without sleeping a fixed amount per attempt.
func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	ticker := time.NewTicker(testTick)
	defer ticker.Stop()
	for {
		if condition() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: condition was not met within %s", what, testTimeout)
		}
		<-ticker.C
	}
}

func hasCondition(conditions []metav1.Condition, conditionType string, status metav1.ConditionStatus, reason string) bool {
	condition := meta.FindStatusCondition(conditions, conditionType)
	if condition == nil {
		return false
	}
	return condition.Status == status && condition.Reason == reason
}

// newDynamicPrefix returns a DynamicPrefix with the metadata the controllers
// rely on: a UID for ownership and a Generation for condition stamping.
func newDynamicPrefix(name string, mutate ...func(*v1alpha1.DynamicPrefix)) *v1alpha1.DynamicPrefix {
	dp := &v1alpha1.DynamicPrefix{
		Name:       name,
		UID:        types.UID(name + "-uid"),
		Generation: 1,
	}
	for _, m := range mutate {
		m(dp)
	}
	return dp
}

// newDynamicIPPool returns a DynamicIPPool with the metadata the controllers
// rely on: a UID for ownership and a Generation for condition stamping.
func newDynamicIPPool(name string, mutate ...func(*v1alpha1.DynamicIPPool)) *v1alpha1.DynamicIPPool {
	pool := &v1alpha1.DynamicIPPool{
		Name:       name,
		UID:        types.UID(name + "-uid"),
		Generation: 1,
	}
	for _, m := range mutate {
		m(pool)
	}
	return pool
}

// newDynamicPrefixReconciler returns a reconciler backed by src together with
// the context that governs its watcher goroutines. The context is canceled at
// the end of the test so no watcher outlives it.
func newDynamicPrefixReconciler(t *testing.T, c client.Client, scheme *runtime.Scheme, src source.Source) (*DynamicPrefixReconciler, context.Context) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	factory := func(v1alpha1.PrefixSourceSpec) (source.Source, error) {
		return src, nil
	}
	r := NewDynamicPrefixReconciler(c, scheme, factory)
	t.Cleanup(r.watchers.StopAll)
	return r, ctx
}

func getDynamicPrefix(t *testing.T, ctx context.Context, c client.Client, name string) *v1alpha1.DynamicPrefix {
	t.Helper()
	var dp v1alpha1.DynamicPrefix
	if err := c.Get(ctx, types.NamespacedName{Name: name}, &dp); err != nil {
		t.Fatalf("get DynamicPrefix %q: %v", name, err)
	}
	return &dp
}

func getDynamicIPPool(t *testing.T, c client.Client, name string) *v1alpha1.DynamicIPPool {
	t.Helper()
	var pool v1alpha1.DynamicIPPool
	if err := c.Get(t.Context(), types.NamespacedName{Name: name}, &pool); err != nil {
		t.Fatalf("get DynamicIPPool %q: %v", name, err)
	}
	return &pool
}

func getUnstructured(t *testing.T, c client.Client, apiVersion, kind, namespace, name string) *unstructured.Unstructured {
	t.Helper()
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion(apiVersion)
	obj.SetKind(kind)
	if err := c.Get(t.Context(), client.ObjectKey{Namespace: namespace, Name: name}, obj); err != nil {
		t.Fatalf("get %s %s/%s: %v", kind, namespace, name, err)
	}
	return obj
}

func listUnstructured(t *testing.T, c client.Client, apiVersion, kind string) []unstructured.Unstructured {
	t.Helper()
	list := &unstructured.UnstructuredList{}
	list.SetAPIVersion(apiVersion)
	list.SetKind(kind)
	if err := c.List(t.Context(), list); err != nil {
		t.Fatalf("list %s: %v", kind, err)
	}
	return list.Items
}

// assertControllerReference verifies that obj is owned by exactly one
// controller reference pointing at owner.
func assertControllerReference(t *testing.T, obj *unstructured.Unstructured, owner *v1alpha1.DynamicIPPool) {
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
