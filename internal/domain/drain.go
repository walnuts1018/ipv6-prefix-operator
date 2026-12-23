// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package domain

import (
	"net/netip"
	"slices"
	"time"
)

// DrainingEntry is a prefix that is still served until ExpiresAt after being
// replaced by a newer active prefix.
type DrainingEntry struct {
	Prefix       netip.Prefix
	DeprecatedAt time.Time
	ExpiresAt    time.Time
}

// DrainState is the normalized drain state of one DynamicPrefix.
type DrainState struct {
	Active      *netip.Prefix
	LastChanged time.Time
	Draining    []DrainingEntry // DeprecatedAt descending (newest first)
}

// DrainConfig controls how prefix changes are drained.
type DrainConfig struct {
	DrainDuration       time.Duration
	MaxDrainingPrefixes int
}

// TransitionResult is the outcome of ReconcileDrain.
type TransitionResult struct {
	State   DrainState
	Changed bool
	// RequeueAfter is the time until the next draining entry expires. It is nil
	// when nothing is draining.
	RequeueAfter *time.Duration
}

// ActiveBlocks returns [Active, Draining[0], Draining[1], ...] in a
// deterministic order so downstream SSA diffs are idempotent.
func (s DrainState) ActiveBlocks() []netip.Prefix {
	blocks := make([]netip.Prefix, 0, 1+len(s.Draining))
	if s.Active != nil {
		blocks = append(blocks, *s.Active)
	}
	for _, entry := range s.Draining {
		blocks = append(blocks, entry.Prefix)
	}
	return blocks
}

// ReconcileDrain advances the drain state machine for one observation.
//
// observed is nil when the source currently reports no preferred prefix; in
// that case the active prefix is kept so a transient observation gap cannot
// empty the pool. Expired draining entries are pruned in every branch.
func ReconcileDrain(now time.Time, cur DrainState, observed *netip.Prefix, cfg DrainConfig) TransitionResult {
	state := cloneDrainState(cur)
	sortDraining(state.Draining)

	if observed == nil {
		pruned := pruneExpired(now, &state)
		return TransitionResult{State: state, Changed: pruned, RequeueAfter: nextExpiry(now, state.Draining)}
	}

	masked := observed.Masked()

	if state.Active == nil {
		state.Active = &masked
		state.LastChanged = now
		state.Draining = nil
		return TransitionResult{State: state, Changed: true}
	}

	if masked == *state.Active {
		pruned := pruneExpired(now, &state)
		return TransitionResult{State: state, Changed: pruned, RequeueAfter: nextExpiry(now, state.Draining)}
	}

	// A -> B -> A flapping must not leave a stale B entry around: drop any
	// draining entry that matches the prefix we are about to activate.
	kept := state.Draining[:0]
	for _, entry := range state.Draining {
		if entry.Prefix != masked {
			kept = append(kept, entry)
		}
	}
	state.Draining = kept

	if cfg.DrainDuration > 0 && cfg.MaxDrainingPrefixes > 0 {
		state.Draining = append([]DrainingEntry{{
			Prefix:       *state.Active,
			DeprecatedAt: now,
			ExpiresAt:    now.Add(cfg.DrainDuration),
		}}, state.Draining...)
	}

	state.Active = &masked
	state.LastChanged = now

	pruneExpired(now, &state)
	sortDraining(state.Draining)
	if len(state.Draining) > cfg.MaxDrainingPrefixes {
		state.Draining = state.Draining[:cfg.MaxDrainingPrefixes]
	}

	return TransitionResult{State: state, Changed: true, RequeueAfter: nextExpiry(now, state.Draining)}
}

func cloneDrainState(cur DrainState) DrainState {
	state := DrainState{LastChanged: cur.LastChanged}
	if cur.Active != nil {
		active := *cur.Active
		state.Active = &active
	}
	state.Draining = slices.Clone(cur.Draining)
	return state
}

func sortDraining(entries []DrainingEntry) {
	slices.SortStableFunc(entries, func(a, b DrainingEntry) int {
		switch {
		case a.DeprecatedAt.After(b.DeprecatedAt):
			return -1
		case a.DeprecatedAt.Before(b.DeprecatedAt):
			return 1
		default:
			return 0
		}
	})
}

// pruneExpired removes entries whose expiry is not after now and reports
// whether anything was removed.
func pruneExpired(now time.Time, state *DrainState) bool {
	kept := state.Draining[:0]
	for _, entry := range state.Draining {
		if now.Before(entry.ExpiresAt) {
			kept = append(kept, entry)
		}
	}
	changed := len(kept) != len(state.Draining)
	state.Draining = kept
	return changed
}

func nextExpiry(now time.Time, entries []DrainingEntry) *time.Duration {
	if len(entries) == 0 {
		return nil
	}
	shortest := entries[0].ExpiresAt.Sub(now)
	for _, entry := range entries[1:] {
		if d := entry.ExpiresAt.Sub(now); d < shortest {
			shortest = d
		}
	}
	if shortest < 0 {
		shortest = 0
	}
	return &shortest
}
