// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package controller

import (
	"context"
	"reflect"

	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// updateStatusWithOptimisticLock retries a status mutation on conflict. mutate
// receives the freshly fetched object so it can recompute the desired status
// from the latest state instead of overwriting concurrent updates.
func updateStatusWithOptimisticLock[T client.Object](
	ctx context.Context,
	c client.Client,
	key client.ObjectKey,
	obj T,
	mutate func(T),
) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := c.Get(ctx, key, obj); err != nil {
			return err
		}
		base := obj.DeepCopyObject().(T)
		mutate(obj)
		if reflect.DeepEqual(base, obj) {
			return nil
		}
		return c.Status().Patch(ctx, obj, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
	})
}
