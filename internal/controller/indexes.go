// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package controller

import (
	"context"
	"fmt"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
)

// IndexDynamicIPPoolPrefixRef indexes DynamicIPPool by spec.prefixRef.name so
// DynamicPrefix updates can enqueue exactly the pools that reference them.
const IndexDynamicIPPoolPrefixRef = ".spec.prefixRef.name"

// SetupIndexesWithManager registers the cross-resource field indexes.
func SetupIndexesWithManager(mgr ctrl.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(
		context.Background(),
		&v1alpha1.DynamicIPPool{},
		IndexDynamicIPPoolPrefixRef,
		func(obj client.Object) []string {
			pool, ok := obj.(*v1alpha1.DynamicIPPool)
			if !ok || pool.Spec.PrefixRef.Name == "" {
				return nil
			}
			return []string{pool.Spec.PrefixRef.Name}
		},
	); err != nil {
		return fmt.Errorf("failed to setup index for DynamicIPPool %s: %w", IndexDynamicIPPoolPrefixRef, err)
	}
	return nil
}
