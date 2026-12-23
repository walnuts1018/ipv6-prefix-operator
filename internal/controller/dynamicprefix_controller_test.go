// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package controller

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/conditions"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/source"
	sourcefake "github.com/walnuts1018/ipv6-prefix-operator/internal/source/fake"
)

func TestDynamicPrefixReconcileAcquiresObservedPrefix(t *testing.T) {
	scheme := testScheme(t)
	dp := newDynamicPrefix("dp")
	c := testClient(t, scheme, dp)
	initial := netip.MustParsePrefix("240b:10:abcd:1200::/64")
	src := &sourcefake.Source{Events: make(chan *netip.Prefix, 16), Initial: new(initial)}
	r, ctx := newDynamicPrefixReconciler(t, c, scheme, src)
	key := types.NamespacedName{Name: dp.Name}

	eventually(t, "acquired prefix status", func() bool {
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		got := getDynamicPrefix(t, ctx, c, dp.Name)
		return got.Status.CurrentPrefix == initial.String() &&
			hasCondition(got.Status.Conditions, conditions.TypePrefixAcquired, metav1.ConditionTrue, conditions.ReasonReady) &&
			hasCondition(got.Status.Conditions, conditions.TypeReady, metav1.ConditionTrue, conditions.ReasonReady)
	})
}

func TestDynamicPrefixReconcileMasksToParentPrefixLength(t *testing.T) {
	scheme := testScheme(t)
	parentPrefixLength := int32(56)
	dp := newDynamicPrefix("dp", func(dp *v1alpha1.DynamicPrefix) {
		dp.Spec.Source.ParentPrefixLength = &parentPrefixLength
	})
	c := testClient(t, scheme, dp)
	observed := netip.MustParsePrefix("240b:10:abcd:1200::/64")
	const want = "240b:10:abcd:1200::/56"
	src := &sourcefake.Source{Events: make(chan *netip.Prefix, 16), Initial: new(observed)}
	r, ctx := newDynamicPrefixReconciler(t, c, scheme, src)
	key := types.NamespacedName{Name: dp.Name}

	eventually(t, "parent prefix status", func() bool {
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		return getDynamicPrefix(t, ctx, c, dp.Name).Status.CurrentPrefix == want
	})
}

func TestDynamicPrefixReconcileDrainsPreviousPrefix(t *testing.T) {
	scheme := testScheme(t)
	drainDuration := 10 * time.Minute
	dp := newDynamicPrefix("dp", func(dp *v1alpha1.DynamicPrefix) {
		dp.Spec.Transition.DrainDuration = metav1.Duration{Duration: drainDuration}
		dp.Spec.Transition.MaxDrainingPrefixes = 2
	})
	c := testClient(t, scheme, dp)
	prefixA := netip.MustParsePrefix("240b:10:abcd:1200::/64")
	prefixB := netip.MustParsePrefix("240b:10:abcd:1201::/64")
	src := &sourcefake.Source{Events: make(chan *netip.Prefix, 16), Initial: new(prefixA)}
	r, ctx := newDynamicPrefixReconciler(t, c, scheme, src)
	fixedNow := time.Date(2026, time.December, 23, 12, 0, 0, 0, time.UTC)
	r.Now = func() time.Time { return fixedNow }
	key := types.NamespacedName{Name: dp.Name}

	eventually(t, "first prefix status", func() bool {
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		return getDynamicPrefix(t, ctx, c, dp.Name).Status.CurrentPrefix == prefixA.String()
	})

	var result ctrl.Result
	eventually(t, "draining status", func() bool {
		select {
		case src.Events <- new(prefixB):
		default:
		}
		var err error
		result, err = r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
		if err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		got := getDynamicPrefix(t, ctx, c, dp.Name)
		return got.Status.CurrentPrefix == prefixB.String() && len(got.Status.DrainingPrefixes) == 1
	})

	got := getDynamicPrefix(t, ctx, c, dp.Name)
	if got.Status.DrainingPrefixes[0].Prefix != prefixA.String() {
		t.Errorf("drainingPrefixes[0].prefix = %q, want %q", got.Status.DrainingPrefixes[0].Prefix, prefixA.String())
	}
	if got.Status.DrainingCount != 1 {
		t.Errorf("drainingCount = %d, want 1", got.Status.DrainingCount)
	}
	if result.RequeueAfter != drainDuration {
		t.Errorf("RequeueAfter = %s, want %s", result.RequeueAfter, drainDuration)
	}
}

func TestDynamicPrefixReconcileKeepsPrefixWithoutObservation(t *testing.T) {
	scheme := testScheme(t)
	dp := newDynamicPrefix("dp")
	c := testClient(t, scheme, dp)
	prefixA := netip.MustParsePrefix("240b:10:abcd:1200::/64")
	src := &sourcefake.Source{Events: make(chan *netip.Prefix, 16), Initial: new(prefixA)}
	r, ctx := newDynamicPrefixReconciler(t, c, scheme, src)
	key := types.NamespacedName{Name: dp.Name}

	eventually(t, "first prefix status", func() bool {
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		return getDynamicPrefix(t, ctx, c, dp.Name).Status.CurrentPrefix == prefixA.String()
	})

	eventually(t, "no preferred prefix status", func() bool {
		select {
		case src.Events <- nil:
		default:
		}
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		got := getDynamicPrefix(t, ctx, c, dp.Name)
		return got.Status.CurrentPrefix == prefixA.String() &&
			hasCondition(got.Status.Conditions, conditions.TypeReady, metav1.ConditionFalse, conditions.ReasonNoPreferredPrefix)
	})
}

func TestDynamicPrefixReconcileReportsSourceError(t *testing.T) {
	scheme := testScheme(t)
	dp := newDynamicPrefix("dp")
	c := testClient(t, scheme, dp)
	factory := func(v1alpha1.PrefixSourceSpec) (source.Source, error) {
		return nil, errors.New("cannot build source")
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	r := NewDynamicPrefixReconciler(c, scheme, factory)
	t.Cleanup(r.watchers.StopAll)
	key := types.NamespacedName{Name: dp.Name}

	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err == nil {
		t.Fatal("Reconcile returned nil error, want the source error")
	}
	got := getDynamicPrefix(t, ctx, c, dp.Name)
	if !hasCondition(got.Status.Conditions, conditions.TypePrefixAcquired, metav1.ConditionFalse, conditions.ReasonSourceError) {
		t.Errorf("PrefixAcquired condition = %+v, want False/%s", got.Status.Conditions, conditions.ReasonSourceError)
	}
	if !hasCondition(got.Status.Conditions, conditions.TypeReady, metav1.ConditionFalse, conditions.ReasonSourceError) {
		t.Errorf("Ready condition = %+v, want False/%s", got.Status.Conditions, conditions.ReasonSourceError)
	}
}

func TestDynamicPrefixReconcileReportsWatchError(t *testing.T) {
	scheme := testScheme(t)
	dp := newDynamicPrefix("dp")
	c := testClient(t, scheme, dp)
	src := &sourcefake.Source{Err: errors.New("watch failed")}
	r, ctx := newDynamicPrefixReconciler(t, c, scheme, src)
	key := types.NamespacedName{Name: dp.Name}

	eventually(t, "source error condition", func() bool {
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err == nil {
			return false
		}
		got := getDynamicPrefix(t, ctx, c, dp.Name)
		return hasCondition(got.Status.Conditions, conditions.TypeReady, metav1.ConditionFalse, conditions.ReasonSourceError)
	})
}

func TestDynamicPrefixReconcileStopsWatcherAfterDeletion(t *testing.T) {
	scheme := testScheme(t)
	dp := newDynamicPrefix("dp")
	c := testClient(t, scheme, dp)
	prefixA := netip.MustParsePrefix("240b:10:abcd:1200::/64")
	src := &sourcefake.Source{Events: make(chan *netip.Prefix, 16), Initial: new(prefixA)}
	r, ctx := newDynamicPrefixReconciler(t, c, scheme, src)
	key := types.NamespacedName{Name: dp.Name}

	eventually(t, "first prefix status", func() bool {
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		return getDynamicPrefix(t, ctx, c, dp.Name).Status.CurrentPrefix == prefixA.String()
	})

	if err := c.Delete(ctx, dp); err != nil {
		t.Fatalf("delete DynamicPrefix: %v", err)
	}
	result, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
	if err != nil {
		t.Fatalf("Reconcile after deletion: %v", err)
	}
	if result != (ctrl.Result{}) {
		t.Errorf("result after deletion = %+v, want the zero result", result)
	}

	r.watchers.mu.Lock()
	_, running := r.watchers.watchers[key]
	r.watchers.mu.Unlock()
	if running {
		t.Error("watcher is still registered after the DynamicPrefix was deleted")
	}
}
