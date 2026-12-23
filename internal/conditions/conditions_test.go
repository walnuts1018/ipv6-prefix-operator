// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package conditions_test

import (
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/walnuts1018/ipv6-prefix-operator/internal/conditions"
)

func TestSetAddsCondition(t *testing.T) {
	var conds []metav1.Condition

	conditions.Set(&conds, 7, conditions.TypeReady, metav1.ConditionTrue, conditions.ReasonReady, "all good")

	if len(conds) != 1 {
		t.Fatalf("len(conditions) = %d, want 1", len(conds))
	}
	got := conds[0]
	if got.Type != conditions.TypeReady {
		t.Errorf("Type = %q, want %q", got.Type, conditions.TypeReady)
	}
	if got.Status != metav1.ConditionTrue {
		t.Errorf("Status = %q, want %q", got.Status, metav1.ConditionTrue)
	}
	if got.Reason != conditions.ReasonReady {
		t.Errorf("Reason = %q, want %q", got.Reason, conditions.ReasonReady)
	}
	if got.Message != "all good" {
		t.Errorf("Message = %q, want %q", got.Message, "all good")
	}
	if got.ObservedGeneration != 7 {
		t.Errorf("ObservedGeneration = %d, want 7", got.ObservedGeneration)
	}
	if got.LastTransitionTime.IsZero() {
		t.Error("LastTransitionTime was not set")
	}
}

func TestSetUpdatesConditionInPlace(t *testing.T) {
	var conds []metav1.Condition
	conditions.Set(&conds, 1, conditions.TypeReady, metav1.ConditionTrue, conditions.ReasonReady, "first")
	if len(conds) != 1 {
		t.Fatalf("len(conditions) = %d, want 1", len(conds))
	}
	first := conds[0]

	// A reason, message or generation change with the same status must update
	// the existing entry and keep LastTransitionTime stable.
	conditions.Set(&conds, 2, conditions.TypeReady, metav1.ConditionTrue, conditions.ReasonObserving, "second")
	if len(conds) != 1 {
		t.Fatalf("same condition type was duplicated: len(conditions) = %d, want 1", len(conds))
	}
	updated := conds[0]
	if updated.Reason != conditions.ReasonObserving {
		t.Errorf("Reason = %q, want %q", updated.Reason, conditions.ReasonObserving)
	}
	if updated.Message != "second" {
		t.Errorf("Message = %q, want %q", updated.Message, "second")
	}
	if updated.ObservedGeneration != 2 {
		t.Errorf("ObservedGeneration = %d, want 2", updated.ObservedGeneration)
	}
	if !updated.LastTransitionTime.Equal(&first.LastTransitionTime) {
		t.Errorf("LastTransitionTime = %v, want unchanged %v", updated.LastTransitionTime, first.LastTransitionTime)
	}

	// A status change must move LastTransitionTime forward.
	time.Sleep(time.Millisecond)
	conditions.Set(&conds, 3, conditions.TypeReady, metav1.ConditionFalse, conditions.ReasonNotReady, "third")
	if len(conds) != 1 {
		t.Fatalf("same condition type was duplicated: len(conditions) = %d, want 1", len(conds))
	}
	changed := conds[0]
	if changed.Status != metav1.ConditionFalse {
		t.Errorf("Status = %q, want %q", changed.Status, metav1.ConditionFalse)
	}
	if !changed.LastTransitionTime.After(first.LastTransitionTime.Time) {
		t.Errorf("LastTransitionTime = %v, want after %v", changed.LastTransitionTime, first.LastTransitionTime)
	}
}

func TestSetKeepsDifferentTypes(t *testing.T) {
	var conds []metav1.Condition

	conditions.Set(&conds, 1, conditions.TypeReady, metav1.ConditionTrue, "", "")
	conditions.Set(&conds, 1, conditions.TypeSynced, metav1.ConditionFalse, "", "")

	if len(conds) != 2 {
		t.Fatalf("len(conditions) = %d, want 2", len(conds))
	}
	if conds[0].Type != conditions.TypeReady || conds[1].Type != conditions.TypeSynced {
		t.Errorf("condition types = [%q, %q], want [%q, %q]",
			conds[0].Type, conds[1].Type, conditions.TypeReady, conditions.TypeSynced)
	}
}

func TestSetDefaultReason(t *testing.T) {
	tests := []struct {
		name   string
		status metav1.ConditionStatus
		reason string
		want   string
	}{
		{name: "true without reason", status: metav1.ConditionTrue, want: conditions.ReasonReady},
		{name: "false without reason", status: metav1.ConditionFalse, want: conditions.ReasonPending},
		{name: "explicit reason is kept", status: metav1.ConditionTrue, reason: conditions.ReasonObserving, want: conditions.ReasonObserving},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var conds []metav1.Condition
			conditions.Set(&conds, 1, conditions.TypeReady, tt.status, tt.reason, "message")
			if len(conds) != 1 {
				t.Fatalf("len(conditions) = %d, want 1", len(conds))
			}
			if got := conds[0].Reason; got != tt.want {
				t.Errorf("Reason = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestIsTrue(t *testing.T) {
	conds := []metav1.Condition{
		{Type: conditions.TypeReady, Status: metav1.ConditionTrue},
		{Type: conditions.TypeSynced, Status: metav1.ConditionFalse},
		{Type: conditions.TypePrefixAcquired, Status: metav1.ConditionUnknown},
	}

	if !conditions.IsTrue(conds, conditions.TypeReady) {
		t.Errorf("IsTrue(%q) = false, want true", conditions.TypeReady)
	}
	if conditions.IsTrue(conds, conditions.TypeSynced) {
		t.Errorf("IsTrue(%q) = true, want false", conditions.TypeSynced)
	}
	if conditions.IsTrue(conds, conditions.TypePrefixAcquired) {
		t.Errorf("IsTrue(%q) = true for Unknown status, want false", conditions.TypePrefixAcquired)
	}
	if conditions.IsTrue(conds, "Missing") {
		t.Error("IsTrue(Missing) = true, want false")
	}
}

func TestGet(t *testing.T) {
	conds := []metav1.Condition{
		{Type: conditions.TypeReady, Status: metav1.ConditionFalse, Reason: conditions.ReasonPending},
	}

	got := conditions.Get(conds, conditions.TypeReady)
	if got == nil {
		t.Fatalf("Get(%q) = nil, want condition", conditions.TypeReady)
	}
	if got.Status != metav1.ConditionFalse || got.Reason != conditions.ReasonPending {
		t.Errorf("Get(%q) = {Status: %q, Reason: %q}, want {Status: %q, Reason: %q}",
			conditions.TypeReady, got.Status, got.Reason, metav1.ConditionFalse, conditions.ReasonPending)
	}
	if conditions.Get(conds, "Missing") != nil {
		t.Error("Get(Missing) != nil, want nil")
	}
}

func TestRemove(t *testing.T) {
	var conds []metav1.Condition
	conditions.Set(&conds, 1, conditions.TypeReady, metav1.ConditionTrue, "", "")
	conditions.Set(&conds, 1, conditions.TypeSynced, metav1.ConditionTrue, "", "")

	conditions.Remove(&conds, conditions.TypeReady)
	if len(conds) != 1 {
		t.Fatalf("len(conditions) = %d after Remove, want 1", len(conds))
	}
	if conds[0].Type != conditions.TypeSynced {
		t.Errorf("remaining condition type = %q, want %q", conds[0].Type, conditions.TypeSynced)
	}

	conditions.Remove(&conds, "Missing")
	if len(conds) != 1 {
		t.Errorf("len(conditions) = %d after removing a missing type, want 1", len(conds))
	}
}

func TestSetAndRemoveNilSlice(t *testing.T) {
	// The helpers silently ignore a nil slice pointer, so callers do not have
	// to allocate a status slice before reporting conditions.
	conditions.Set(nil, 1, conditions.TypeReady, metav1.ConditionTrue, "", "")
	conditions.Remove(nil, conditions.TypeReady)
}
