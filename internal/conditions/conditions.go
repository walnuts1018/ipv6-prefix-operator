// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

// Package conditions centralizes condition types, reasons and helpers so every
// controller reports status consistently.
package conditions

import (
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Condition types.
const (
	// TypeReady is the aggregate readiness condition.
	TypeReady = "Ready"

	// TypePrefixAcquired reports whether a preferred prefix is currently
	// observed for a DynamicPrefix.
	TypePrefixAcquired = "PrefixAcquired"

	// TypeSynced reports whether a DynamicIPPool target resource matches the
	// derived blocks.
	TypeSynced = "Synced"
)

// Condition reasons.
const (
	ReasonReady             = "Ready"
	ReasonNotReady          = "NotReady"
	ReasonPending           = "Pending"
	ReasonObserving         = "Observing"
	ReasonNoPreferredPrefix = "NoPreferredPrefix"
	ReasonPrefixNotReady    = "PrefixNotReady"
	ReasonSourceError       = "SourceError"
	ReasonInvalidSpec       = "InvalidSpec"
	ReasonDerivationError   = "DerivationError"
	ReasonTargetError       = "TargetError"
	ReasonApplied           = "Applied"
)

// Set adds or updates a condition and stamps the given generation.
func Set(conditions *[]metav1.Condition, generation int64, conditionType string, status metav1.ConditionStatus, reason, message string) {
	if conditions == nil {
		return
	}
	if reason == "" {
		if status == metav1.ConditionTrue {
			reason = ReasonReady
		} else {
			reason = ReasonPending
		}
	}
	meta.SetStatusCondition(conditions, metav1.Condition{
		Type:               conditionType,
		Status:             status,
		ObservedGeneration: generation,
		Reason:             reason,
		Message:            message,
	})
}

// IsTrue reports whether the named condition is True.
func IsTrue(conditions []metav1.Condition, conditionType string) bool {
	return meta.IsStatusConditionTrue(conditions, conditionType)
}

// Get returns the named condition, or nil when absent.
func Get(conditions []metav1.Condition, conditionType string) *metav1.Condition {
	return meta.FindStatusCondition(conditions, conditionType)
}

// Remove deletes the named condition.
func Remove(conditions *[]metav1.Condition, conditionType string) {
	if conditions == nil {
		return
	}
	meta.RemoveStatusCondition(conditions, conditionType)
}
