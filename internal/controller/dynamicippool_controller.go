// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package controller

import (
	"context"
	"fmt"
	"net/netip"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/conditions"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/domain"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/metrics"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/target"
)

// DynamicIPPoolReconciler derives address blocks from a DynamicPrefix and
// synchronizes them into the configured target resource.
type DynamicIPPoolReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=prefix.walnuts.dev,resources=dynamicippools,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=prefix.walnuts.dev,resources=dynamicippools/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=prefix.walnuts.dev,resources=dynamicippools/finalizers,verbs=update
// +kubebuilder:rbac:groups=prefix.walnuts.dev,resources=dynamicprefixes,verbs=get;list;watch
// +kubebuilder:rbac:groups=cilium.io,resources=ciliumloadbalancerippools;ciliumcidrgroups,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=metallb.io,resources=ipaddresspools,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=gateways,verbs=get;list;watch;patch

// Reconcile derives the active blocks and applies them to the target.
func (r *DynamicIPPoolReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var pool v1alpha1.DynamicIPPool
	if err := r.Get(ctx, req.NamespacedName, &pool); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	var dynamicPrefix v1alpha1.DynamicPrefix
	if err := r.Get(ctx, types.NamespacedName{Name: pool.Spec.PrefixRef.Name}, &dynamicPrefix); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, r.setNotReady(ctx, req.NamespacedName, conditions.ReasonPrefixNotReady,
				fmt.Sprintf("DynamicPrefix %q does not exist", pool.Spec.PrefixRef.Name))
		}
		return ctrl.Result{}, err
	}
	if dynamicPrefix.Status.CurrentPrefix == "" {
		return ctrl.Result{}, r.setNotReady(ctx, req.NamespacedName, conditions.ReasonPrefixNotReady,
			fmt.Sprintf("DynamicPrefix %q has no current prefix yet", pool.Spec.PrefixRef.Name))
	}

	blocks, err := deriveBlocks(&pool, prefixStrings(&dynamicPrefix))
	if err != nil {
		metrics.ReconcileError(ctx, "dynamicippool")
		return ctrl.Result{}, r.setNotReady(ctx, req.NamespacedName, conditions.ReasonDerivationError, err.Error())
	}

	adapter, err := target.NewAdapter(pool.Spec.Target)
	if err != nil {
		metrics.ReconcileError(ctx, "dynamicippool")
		return ctrl.Result{}, r.setNotReady(ctx, req.NamespacedName, conditions.ReasonInvalidSpec, err.Error())
	}

	if err := adapter.Reconcile(ctx, r.Client, &pool, blocks); err != nil {
		metrics.ReconcileError(ctx, "dynamicippool")
		conditionErr := r.setNotReady(ctx, req.NamespacedName, conditions.ReasonTargetError, err.Error())
		if conditionErr != nil {
			return ctrl.Result{}, conditionErr
		}
		return ctrl.Result{}, err
	}

	activeBlocks := make([]string, 0, len(blocks))
	for _, block := range blocks {
		activeBlocks = append(activeBlocks, block.String())
	}
	if err := updateStatusWithOptimisticLock(ctx, r.Client, req.NamespacedName, &v1alpha1.DynamicIPPool{}, func(latest *v1alpha1.DynamicIPPool) {
		latest.Status.ObservedGeneration = latest.Generation
		latest.Status.ActiveBlocks = activeBlocks
		conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypeSynced, metav1.ConditionTrue, conditions.ReasonApplied,
			fmt.Sprintf("applied %d block(s)", len(blocks)))
		conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypeReady, metav1.ConditionTrue, conditions.ReasonReady,
			fmt.Sprintf("target %s/%s is synchronized", pool.Spec.Target.Provider, target.TargetName(pool.Spec.Target, &pool)))
	}); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

// setNotReady records a failed synchronization without touching the target.
func (r *DynamicIPPoolReconciler) setNotReady(ctx context.Context, key types.NamespacedName, reason, message string) error {
	err := updateStatusWithOptimisticLock(ctx, r.Client, key, &v1alpha1.DynamicIPPool{}, func(latest *v1alpha1.DynamicIPPool) {
		latest.Status.ObservedGeneration = latest.Generation
		conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypeSynced, metav1.ConditionFalse, reason, message)
		conditions.Set(&latest.Status.Conditions, latest.Generation, conditions.TypeReady, metav1.ConditionFalse, reason, message)
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// prefixStrings returns the active prefix followed by the draining prefixes in
// their deterministic order.
func prefixStrings(dynamicPrefix *v1alpha1.DynamicPrefix) []string {
	result := make([]string, 0, 1+len(dynamicPrefix.Status.DrainingPrefixes))
	if dynamicPrefix.Status.CurrentPrefix != "" {
		result = append(result, dynamicPrefix.Status.CurrentPrefix)
	}
	for _, draining := range dynamicPrefix.Status.DrainingPrefixes {
		result = append(result, draining.Prefix)
	}
	return result
}

// deriveBlocks applies the configured derivation to every served prefix,
// preserving order and removing duplicates.
func deriveBlocks(pool *v1alpha1.DynamicIPPool, prefixes []string) ([]domain.IPBlock, error) {
	derivation := pool.Spec.Derivation
	if (derivation.Subnet == nil) == (derivation.AddressRange == nil) {
		return nil, fmt.Errorf("exactly one of subnet or addressRange must be set")
	}

	var (
		blocks []domain.IPBlock
		seen   = map[string]struct{}{}
	)
	appendBlock := func(block domain.IPBlock) {
		key := block.String()
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		blocks = append(blocks, block)
	}

	for _, raw := range prefixes {
		parent, err := netip.ParsePrefix(raw)
		if err != nil {
			return nil, fmt.Errorf("parse prefix %q: %w", raw, err)
		}
		parent = parent.Masked()

		if derivation.Subnet != nil {
			targetBits := int(derivation.Subnet.PrefixLength)
			if targetBits == 0 {
				targetBits = 64
			}
			subnet, err := domain.DeriveSubnet(parent, derivation.Subnet.SubnetID, targetBits)
			if err != nil {
				return nil, fmt.Errorf("derive subnet from %s: %w", parent, err)
			}
			appendBlock(domain.IPBlock{CIDR: &subnet})
			continue
		}

		start, err := netip.ParseAddr(derivation.AddressRange.StartOffset)
		if err != nil {
			return nil, fmt.Errorf("parse startOffset %q: %w", derivation.AddressRange.StartOffset, err)
		}
		stop, err := netip.ParseAddr(derivation.AddressRange.StopOffset)
		if err != nil {
			return nil, fmt.Errorf("parse stopOffset %q: %w", derivation.AddressRange.StopOffset, err)
		}
		block, err := domain.DeriveRange(parent, start, stop)
		if err != nil {
			return nil, fmt.Errorf("derive range from %s: %w", parent, err)
		}
		appendBlock(block)
	}
	return blocks, nil
}

// SetupWithManager wires the DynamicIPPool controller and its DynamicPrefix
// watch.
func (r *DynamicIPPoolReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.DynamicIPPool{}).
		Watches(&v1alpha1.DynamicPrefix{}, handler.EnqueueRequestsFromMapFunc(r.mapDynamicPrefixToPools)).
		Complete(r)
}

func (r *DynamicIPPoolReconciler) mapDynamicPrefixToPools(ctx context.Context, obj client.Object) []reconcile.Request {
	var pools v1alpha1.DynamicIPPoolList
	err := r.List(ctx, &pools, client.MatchingFields{IndexDynamicIPPoolPrefixRef: obj.GetName()})
	if err != nil {
		// The index may not be available (for example in a minimal test
		// environment), so fall back to listing everything.
		if err := r.List(ctx, &pools); err != nil {
			return nil
		}
	}
	requests := make([]reconcile.Request, 0, len(pools.Items))
	for i := range pools.Items {
		if pools.Items[i].Spec.PrefixRef.Name != obj.GetName() {
			continue
		}
		requests = append(requests, reconcile.Request{Name: pools.Items[i].Name})
	}
	return requests
}
