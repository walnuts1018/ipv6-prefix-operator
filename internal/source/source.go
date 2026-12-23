// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

// Package source defines the host network observation interface consumed by
// the DynamicPrefix controller.
package source

import (
	"context"
	"net/netip"
	"time"
)

// ObservedPrefix is one IPv6 address observed on the host interface.
type ObservedPrefix struct {
	Prefix netip.Prefix
	// Preferred is false when IFA_F_DEPRECATED is set or the preferred
	// lifetime is zero.
	Preferred bool
	// ValidFor is the remaining valid lifetime (math.MaxInt64 for infinity).
	ValidFor time.Duration
}

// Source watches host network state.
type Source interface {
	// Watch emits the current best preferred prefix (or nil if none exists) on
	// startup and whenever the underlying network state changes, until ctx is
	// canceled.
	Watch(ctx context.Context) (<-chan *netip.Prefix, error)
}
