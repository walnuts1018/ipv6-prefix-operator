// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package controller

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	crsource "sigs.k8s.io/controller-runtime/pkg/source"

	"github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/conditions"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/domain"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/metrics"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/source"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/source/ndp"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/source/netlink"
)

// SourceFactory builds the host observation source for a DynamicPrefix spec.
type SourceFactory func(spec v1alpha1.PrefixSourceSpec) (source.Source, error)

// DynamicPrefixReconciler observes the host IPv6 prefix and maintains the
// draining-aware status of a DynamicPrefix.
type DynamicPrefixReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// SourceFactory builds the host observation source. Defaults to
	// DefaultSourceFactory.
	SourceFactory SourceFactory

	// Now is replaceable in tests. Defaults to time.Now.
	Now func() time.Time

	watchers *prefixWatcherManager
}

// NewDynamicPrefixReconciler builds a reconciler with its own watcher manager.
func NewDynamicPrefixReconciler(c client.Client, scheme *runtime.Scheme, factory SourceFactory) *DynamicPrefixReconciler {
	return &DynamicPrefixReconciler{
		Client:        c,
		Scheme:        scheme,
		SourceFactory: factory,
		Now:           time.Now,
		watchers:      newPrefixWatcherManager(),
	}
}

// DefaultSourceFactory selects the Netlink or RouterAdvertisement source from
// the DynamicPrefix spec.
func DefaultSourceFactory(spec v1alpha1.PrefixSourceSpec) (source.Source, error) {
	excludes := make([]netip.Prefix, 0, len(spec.ExcludePrefixes))
	for _, raw := range spec.ExcludePrefixes {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			return nil, fmt.Errorf("parse exclude prefix %q: %w", raw, err)
		}
		excludes = append(excludes, prefix.Masked())
	}

	switch spec.Type {
	case "", v1alpha1.PrefixSourceNetlink:
		return netlink.New(netlink.Config{Interface: spec.Interface, ExcludePrefixes: excludes}), nil
	case v1alpha1.PrefixSourceRouterAdvertisement:
		return ndp.New(ndp.Config{Interface: spec.Interface, ExcludePrefixes: excludes}), nil
	default:
		return nil, fmt.Errorf("unsupported prefix source type %q", spec.Type)
	}
}

// +kubebuilder:rbac:groups=prefix.walnuts.dev,resources=dynamicprefixes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=prefix.walnuts.dev,resources=dynamicprefixes/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=prefix.walnuts.dev,resources=dynamicprefixes/finalizers,verbs=update

// Reconcile observes the source and advances the drain state machine.
func (r *DynamicPrefixReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := ctrl.LoggerFrom(ctx)

	var dp v1alpha1.DynamicPrefix
	if err := r.Get(ctx, req.NamespacedName, &dp); err != nil {
		if apierrors.IsNotFound(err) {
			r.watchers.Stop(req.NamespacedName)
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	watcher := r.watchers.Ensure(ctx, req.NamespacedName, dp.Spec.Source, func() (source.Source, error) {
		return r.SourceFactory(dp.Spec.Source)
	})
	observed, hasObservation, watchErr := watcher.Snapshot()
	if watchErr != nil {
		metrics.ReconcileError(ctx, "dynamicprefix")
		if err := r.patchConditions(ctx, req.NamespacedName, func(latest *v1alpha1.DynamicPrefix) {
			conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypePrefixAcquired, metav1.ConditionFalse, conditions.ReasonSourceError, watchErr.Error())
			conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypeReady, metav1.ConditionFalse, conditions.ReasonSourceError, watchErr.Error())
			latest.Status.ObservedGeneration = latest.Generation
		}); err != nil {
			return ctrl.Result{}, err
		}
		// Drop the failed watcher so the rate-limited retry can rebuild it.
		r.watchers.Stop(req.NamespacedName)
		return ctrl.Result{}, watchErr
	}
	if !hasObservation {
		if err := r.patchConditions(ctx, req.NamespacedName, func(latest *v1alpha1.DynamicPrefix) {
			conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypePrefixAcquired, metav1.ConditionFalse, conditions.ReasonObserving, "waiting for the first prefix observation")
			conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypeReady, metav1.ConditionFalse, conditions.ReasonObserving, "waiting for the first prefix observation")
			latest.Status.ObservedGeneration = latest.Generation
		}); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	effective := observed
	if observed != nil && dp.Spec.Source.ParentPrefixLength != nil {
		parent, err := domain.ExtractParent(*observed, int(*dp.Spec.Source.ParentPrefixLength))
		if err != nil {
			if patchErr := r.patchConditions(ctx, req.NamespacedName, func(latest *v1alpha1.DynamicPrefix) {
				conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypePrefixAcquired, metav1.ConditionFalse, conditions.ReasonInvalidSpec, err.Error())
				conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypeReady, metav1.ConditionFalse, conditions.ReasonInvalidSpec, err.Error())
				latest.Status.ObservedGeneration = latest.Generation
			}); patchErr != nil {
				return ctrl.Result{}, patchErr
			}
			return ctrl.Result{}, nil
		}
		effective = &parent
	}

	var (
		requeueAfter  *time.Duration
		drainingCount int
		activeChanged bool
		mutateErr     error
	)
	if err := updateStatusWithOptimisticLock(ctx, r.Client, req.NamespacedName, &v1alpha1.DynamicPrefix{}, func(latest *v1alpha1.DynamicPrefix) {
		mutateErr = nil
		state, err := drainStateFromStatus(latest.Status)
		if err != nil {
			mutateErr = err
			return
		}
		now := r.now()
		previousActive := state.Active
		result := domain.ReconcileDrain(now, state, effective, domain.DrainConfig{
			DrainDuration:       latest.Spec.Transition.DrainDuration.Duration,
			MaxDrainingPrefixes: int(latest.Spec.Transition.MaxDrainingPrefixes),
		})
		applyDrainState(&latest.Status, result.State)
		requeueAfter = result.RequeueAfter
		drainingCount = len(result.State.Draining)
		activeChanged = !samePrefix(previousActive, result.State.Active)

		if effective != nil {
			message := fmt.Sprintf("preferred prefix %s", effective)
			conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypePrefixAcquired, metav1.ConditionTrue, conditions.ReasonReady, message)
			conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypeReady, metav1.ConditionTrue, conditions.ReasonReady, message)
		} else {
			message := "no preferred prefix is currently observed; keeping the last active prefix"
			conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypePrefixAcquired, metav1.ConditionFalse, conditions.ReasonNoPreferredPrefix, message)
			conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypeReady, metav1.ConditionFalse, conditions.ReasonNoPreferredPrefix, message)
		}
		latest.Status.ObservedGeneration = latest.Generation
	}); err != nil {
		if apierrors.IsNotFound(err) {
			r.watchers.Stop(req.NamespacedName)
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	active := int64(0)
	if observed != nil {
		active = 1
	}
	metrics.RecordActivePrefixes(ctx, dp.Name, active, int64(drainingCount))
	if activeChanged {
		metrics.PrefixChanged(ctx, dp.Name)
	}

	if mutateErr != nil {
		metrics.ReconcileError(ctx, "dynamicprefix")
		log.Error(mutateErr, "failed to interpret DynamicPrefix status")
		return ctrl.Result{}, mutateErr
	}
	if requeueAfter != nil {
		return ctrl.Result{RequeueAfter: *requeueAfter}, nil
	}
	return ctrl.Result{}, nil
}

func (r *DynamicPrefixReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *DynamicPrefixReconciler) patchConditions(ctx context.Context, key types.NamespacedName, mutate func(*v1alpha1.DynamicPrefix)) error {
	err := updateStatusWithOptimisticLock(ctx, r.Client, key, &v1alpha1.DynamicPrefix{}, mutate)
	if apierrors.IsNotFound(err) {
		r.watchers.Stop(key)
		return nil
	}
	return err
}

// SetupWithManager wires the DynamicPrefix controller and the channel source
// fed by the host watchers.
func (r *DynamicPrefixReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.watchers == nil {
		r.watchers = newPrefixWatcherManager()
	}
	if r.SourceFactory == nil {
		r.SourceFactory = DefaultSourceFactory
	}
	if r.Now == nil {
		r.Now = time.Now
	}
	if err := ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.DynamicPrefix{}).
		WatchesRawSource(crsource.Channel(r.watchers.Events(), &handler.EnqueueRequestForObject{})).
		Complete(r); err != nil {
		return err
	}
	// Start stops the watcher goroutines when the manager shuts down.
	return mgr.Add(r)
}

// Start implements manager.Runnable. The watchers outlive individual Reconcile
// calls, so they are canceled here when the manager's context ends.
func (r *DynamicPrefixReconciler) Start(ctx context.Context) error {
	<-ctx.Done()
	r.watchers.StopAll()
	return nil
}

func samePrefix(a, b *netip.Prefix) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func drainStateFromStatus(status v1alpha1.DynamicPrefixStatus) (domain.DrainState, error) {
	state := domain.DrainState{}
	if status.CurrentPrefix != "" {
		prefix, err := netip.ParsePrefix(status.CurrentPrefix)
		if err != nil {
			return state, fmt.Errorf("parse status.currentPrefix %q: %w", status.CurrentPrefix, err)
		}
		masked := prefix.Masked()
		state.Active = &masked
	}
	if status.LastChangedTime != nil {
		state.LastChanged = status.LastChangedTime.Time
	}
	for _, entry := range status.DrainingPrefixes {
		prefix, err := netip.ParsePrefix(entry.Prefix)
		if err != nil {
			return state, fmt.Errorf("parse draining prefix %q: %w", entry.Prefix, err)
		}
		state.Draining = append(state.Draining, domain.DrainingEntry{
			Prefix:       prefix.Masked(),
			DeprecatedAt: entry.DeprecatedAt.Time,
			ExpiresAt:    entry.ExpiresAt.Time,
		})
	}
	return state, nil
}

func applyDrainState(status *v1alpha1.DynamicPrefixStatus, state domain.DrainState) {
	if state.Active != nil {
		status.CurrentPrefix = state.Active.String()
	} else {
		status.CurrentPrefix = ""
	}
	if state.LastChanged.IsZero() {
		status.LastChangedTime = nil
	} else {
		lastChanged := metav1.NewTime(state.LastChanged)
		status.LastChangedTime = &lastChanged
	}
	if len(state.Draining) == 0 {
		status.DrainingPrefixes = nil
	} else {
		draining := make([]v1alpha1.DrainingPrefix, 0, len(state.Draining))
		for _, entry := range state.Draining {
			draining = append(draining, v1alpha1.DrainingPrefix{
				Prefix:       entry.Prefix.String(),
				DeprecatedAt: metav1.NewTime(entry.DeprecatedAt),
				ExpiresAt:    metav1.NewTime(entry.ExpiresAt),
			})
		}
		status.DrainingPrefixes = draining
	}
	status.DrainingCount = int32(len(state.Draining))
}

// prefixWatcher watches one DynamicPrefix's source and publishes changes.
type prefixWatcher struct {
	spec   v1alpha1.PrefixSourceSpec
	cancel context.CancelFunc

	mu             sync.Mutex
	observed       *netip.Prefix
	hasObservation bool
	err            error
}

// Snapshot returns the last observation and the current watch error.
func (w *prefixWatcher) Snapshot() (*netip.Prefix, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var observed *netip.Prefix
	if w.observed != nil {
		value := *w.observed
		observed = &value
	}
	return observed, w.hasObservation, w.err
}

func (w *prefixWatcher) setObserved(prefix *netip.Prefix) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if prefix == nil {
		w.observed = nil
	} else {
		value := prefix.Masked()
		w.observed = &value
	}
	w.hasObservation = true
	w.err = nil
}

func (w *prefixWatcher) setError(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.err = err
}

// prefixWatcherManager owns the watcher goroutines keyed by DynamicPrefix.
type prefixWatcherManager struct {
	events chan event.GenericEvent

	mu       sync.Mutex
	watchers map[types.NamespacedName]*prefixWatcher
}

func newPrefixWatcherManager() *prefixWatcherManager {
	return &prefixWatcherManager{
		events:   make(chan event.GenericEvent, 128),
		watchers: map[types.NamespacedName]*prefixWatcher{},
	}
}

// Events is the channel source consumed by the controller.
func (m *prefixWatcherManager) Events() <-chan event.GenericEvent {
	return m.events
}

// Ensure returns a running watcher for key, restarting it when the source spec
// changed. A failed watcher is returned as-is so the caller can observe its
// error; the caller stops it to allow a later retry to rebuild it.
func (m *prefixWatcherManager) Ensure(ctx context.Context, key types.NamespacedName, spec v1alpha1.PrefixSourceSpec, build func() (source.Source, error)) *prefixWatcher {
	m.mu.Lock()
	defer m.mu.Unlock()

	if existing, ok := m.watchers[key]; ok {
		if reflect.DeepEqual(existing.spec, spec) {
			return existing
		}
		if existing.cancel != nil {
			existing.cancel()
		}
		delete(m.watchers, key)
	}

	src, err := build()
	if err != nil {
		failed := &prefixWatcher{spec: spec}
		failed.setError(err)
		m.watchers[key] = failed
		return failed
	}

	// The watcher outlives this Reconcile call, so it must not inherit the
	// request's cancellation. Stop and StopAll cancel it explicitly.
	watchCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	watcher := &prefixWatcher{spec: spec, cancel: cancel}
	m.watchers[key] = watcher
	go m.run(watchCtx, key, src, watcher)
	return watcher
}

// Stop cancels and forgets the watcher for key.
func (m *prefixWatcherManager) Stop(key types.NamespacedName) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.watchers[key]; ok {
		if existing.cancel != nil {
			existing.cancel()
		}
		delete(m.watchers, key)
	}
}

// StopAll cancels every watcher. It runs when the manager shuts down.
func (m *prefixWatcherManager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, watcher := range m.watchers {
		if watcher.cancel != nil {
			watcher.cancel()
		}
		delete(m.watchers, key)
	}
}

func (m *prefixWatcherManager) run(ctx context.Context, key types.NamespacedName, src source.Source, watcher *prefixWatcher) {
	events, err := src.Watch(ctx)
	if err != nil {
		watcher.setError(err)
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case prefix, ok := <-events:
			if !ok {
				if ctx.Err() == nil {
					watcher.setError(errors.New("source watch closed unexpectedly"))
				}
				return
			}
			watcher.setObserved(prefix)
			select {
			case m.events <- event.GenericEvent{Object: &v1alpha1.DynamicPrefix{Name: key.Name}}:
			case <-ctx.Done():
				return
			}
		}
	}
}
