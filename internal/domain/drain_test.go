// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package domain

import (
	"net/netip"
	"slices"
	"testing"
	"time"
)

var (
	drainNow = time.Date(2026, time.December, 23, 12, 0, 0, 0, time.UTC)
	drainCfg = DrainConfig{DrainDuration: 10 * time.Minute, MaxDrainingPrefixes: 2}
	prefixA  = netip.MustParsePrefix("240b:10:abcd:1200::/64")
	prefixB  = netip.MustParsePrefix("240b:10:abcd:1201::/64")
	prefixC  = netip.MustParsePrefix("240b:10:abcd:1202::/64")
	prefixD  = netip.MustParsePrefix("240b:10:abcd:1203::/64")
)

func assertDrainState(t *testing.T, got, want DrainState) {
	t.Helper()
	if (got.Active == nil) != (want.Active == nil) {
		t.Fatalf("Active = %v, want %v", got.Active, want.Active)
	}
	if got.Active != nil && *got.Active != *want.Active {
		t.Errorf("Active = %s, want %s", *got.Active, *want.Active)
	}
	if !got.LastChanged.Equal(want.LastChanged) {
		t.Errorf("LastChanged = %s, want %s", got.LastChanged, want.LastChanged)
	}
	if len(got.Draining) != len(want.Draining) {
		t.Fatalf("Draining = %v, want %v", got.Draining, want.Draining)
	}
	for i := range want.Draining {
		if got.Draining[i].Prefix != want.Draining[i].Prefix {
			t.Errorf("Draining[%d].Prefix = %s, want %s", i, got.Draining[i].Prefix, want.Draining[i].Prefix)
		}
		if !got.Draining[i].DeprecatedAt.Equal(want.Draining[i].DeprecatedAt) {
			t.Errorf("Draining[%d].DeprecatedAt = %s, want %s", i, got.Draining[i].DeprecatedAt, want.Draining[i].DeprecatedAt)
		}
		if !got.Draining[i].ExpiresAt.Equal(want.Draining[i].ExpiresAt) {
			t.Errorf("Draining[%d].ExpiresAt = %s, want %s", i, got.Draining[i].ExpiresAt, want.Draining[i].ExpiresAt)
		}
	}
}

func assertRequeueAfter(t *testing.T, got, want *time.Duration) {
	t.Helper()
	if (got == nil) != (want == nil) {
		t.Fatalf("RequeueAfter = %v, want %v", got, want)
	}
	if got != nil && *got != *want {
		t.Errorf("RequeueAfter = %s, want %s", *got, *want)
	}
}

func assertTransition(t *testing.T, got TransitionResult, wantState DrainState, wantChanged bool, wantRequeue *time.Duration) {
	t.Helper()
	assertDrainState(t, got.State, wantState)
	if got.Changed != wantChanged {
		t.Errorf("Changed = %t, want %t", got.Changed, wantChanged)
	}
	assertRequeueAfter(t, got.RequeueAfter, wantRequeue)
}

func drainingPrefixes(state DrainState) []netip.Prefix {
	out := make([]netip.Prefix, len(state.Draining))
	for i, entry := range state.Draining {
		out[i] = entry.Prefix
	}
	return out
}

func TestReconcileDrainFirstObservation(t *testing.T) {
	got := ReconcileDrain(drainNow, DrainState{}, new(prefixA), drainCfg)

	want := DrainState{Active: new(prefixA), LastChanged: drainNow}
	assertTransition(t, got, want, true, nil)
	if len(got.State.Draining) != 0 {
		t.Errorf("Draining = %v, want empty", got.State.Draining)
	}
}

func TestReconcileDrainSamePrefix(t *testing.T) {
	lastChanged := drainNow.Add(-time.Hour)
	expired := DrainingEntry{Prefix: prefixB, DeprecatedAt: drainNow.Add(-20 * time.Minute), ExpiresAt: drainNow.Add(-5 * time.Minute)}
	valid := DrainingEntry{Prefix: prefixC, DeprecatedAt: drainNow.Add(-10 * time.Minute), ExpiresAt: drainNow.Add(5 * time.Minute)}

	tests := []struct {
		name        string
		cur         DrainState
		observed    netip.Prefix
		want        DrainState
		wantChange  bool
		wantRequeue *time.Duration
	}{
		{
			name:        "keeps state when the same prefix is observed again",
			cur:         DrainState{Active: new(prefixA), LastChanged: lastChanged, Draining: []DrainingEntry{valid}},
			observed:    prefixA,
			want:        DrainState{Active: new(prefixA), LastChanged: lastChanged, Draining: []DrainingEntry{valid}},
			wantRequeue: new(5 * time.Minute),
		},
		{
			name:        "prunes only expired draining entries when the same prefix is observed",
			cur:         DrainState{Active: new(prefixA), LastChanged: lastChanged, Draining: []DrainingEntry{expired, valid}},
			observed:    prefixA,
			want:        DrainState{Active: new(prefixA), LastChanged: lastChanged, Draining: []DrainingEntry{valid}},
			wantChange:  true,
			wantRequeue: new(5 * time.Minute),
		},
		{
			name:     "masks host bits in the observation before comparing",
			cur:      DrainState{Active: new(prefixA), LastChanged: lastChanged},
			observed: netip.MustParsePrefix("240b:10:abcd:1200:1234::/64"),
			want:     DrainState{Active: new(prefixA), LastChanged: lastChanged},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ReconcileDrain(drainNow, tt.cur, new(tt.observed), drainCfg)
			assertTransition(t, got, tt.want, tt.wantChange, tt.wantRequeue)
		})
	}
}

func TestReconcileDrainTransitionDeprecatesOldActive(t *testing.T) {
	lastChanged := drainNow.Add(-time.Hour)
	cur := DrainState{Active: new(prefixA), LastChanged: lastChanged}

	got := ReconcileDrain(drainNow, cur, new(prefixB), drainCfg)

	want := DrainState{
		Active:      new(prefixB),
		LastChanged: drainNow,
		Draining: []DrainingEntry{{
			Prefix:       prefixA,
			DeprecatedAt: drainNow,
			ExpiresAt:    drainNow.Add(10 * time.Minute),
		}},
	}
	assertTransition(t, got, want, true, new(10*time.Minute))
}

func TestReconcileDrainPrunesExpiredEntries(t *testing.T) {
	tests := []struct {
		name      string
		expiresAt time.Time
		wantKept  bool
	}{
		{
			name:      "prunes an entry expiring exactly now",
			expiresAt: drainNow,
			wantKept:  false,
		},
		{
			name:      "prunes an entry that expired before now",
			expiresAt: drainNow.Add(-time.Nanosecond),
			wantKept:  false,
		},
		{
			name:      "keeps an entry that expires after now",
			expiresAt: drainNow.Add(time.Nanosecond),
			wantKept:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := DrainingEntry{Prefix: prefixB, DeprecatedAt: drainNow.Add(-10 * time.Minute), ExpiresAt: tt.expiresAt}
			cur := DrainState{Active: new(prefixA), Draining: []DrainingEntry{entry}}

			got := ReconcileDrain(drainNow, cur, new(prefixA), drainCfg)

			want := DrainState{Active: new(prefixA)}
			var wantRequeue *time.Duration
			if tt.wantKept {
				want.Draining = []DrainingEntry{entry}
				wantRequeue = new(time.Nanosecond)
			}
			assertTransition(t, got, want, !tt.wantKept, wantRequeue)
		})
	}
}

func TestReconcileDrainLimitsDrainingEntries(t *testing.T) {
	steps := []struct {
		observed     netip.Prefix
		wantActive   netip.Prefix
		wantDraining []netip.Prefix
	}{
		{observed: prefixA, wantActive: prefixA, wantDraining: nil},
		{observed: prefixB, wantActive: prefixB, wantDraining: []netip.Prefix{prefixA}},
		{observed: prefixC, wantActive: prefixC, wantDraining: []netip.Prefix{prefixB, prefixA}},
		{observed: prefixD, wantActive: prefixD, wantDraining: []netip.Prefix{prefixC, prefixB}},
	}

	state := DrainState{}
	for i, step := range steps {
		result := ReconcileDrain(drainNow, state, new(step.observed), drainCfg)
		state = result.State

		if state.Active == nil || *state.Active != step.wantActive {
			t.Fatalf("step %d: Active = %v, want %s", i, state.Active, step.wantActive)
		}
		if got := drainingPrefixes(state); !slices.Equal(got, step.wantDraining) {
			t.Fatalf("step %d: Draining = %v, want %v", i, got, step.wantDraining)
		}
	}
}

func TestReconcileDrainFlappingRemovesStaleEntries(t *testing.T) {
	steps := []struct {
		observed     netip.Prefix
		wantActive   netip.Prefix
		wantDraining []netip.Prefix
	}{
		{observed: prefixA, wantActive: prefixA, wantDraining: nil},
		{observed: prefixB, wantActive: prefixB, wantDraining: []netip.Prefix{prefixA}},
		{observed: prefixA, wantActive: prefixA, wantDraining: []netip.Prefix{prefixB}},
		{observed: prefixB, wantActive: prefixB, wantDraining: []netip.Prefix{prefixA}},
	}

	state := DrainState{}
	for i, step := range steps {
		result := ReconcileDrain(drainNow, state, new(step.observed), drainCfg)
		state = result.State

		if state.Active == nil || *state.Active != step.wantActive {
			t.Fatalf("step %d: Active = %v, want %s", i, state.Active, step.wantActive)
		}
		got := drainingPrefixes(state)
		if !slices.Equal(got, step.wantDraining) {
			t.Fatalf("step %d: Draining = %v, want %v", i, got, step.wantDraining)
		}
		if slices.Contains(got, *state.Active) {
			t.Fatalf("step %d: Draining %v contains the active prefix %s", i, got, *state.Active)
		}
		if len(slices.Compact(slices.Clone(got))) != len(got) {
			t.Fatalf("step %d: Draining %v contains duplicates", i, got)
		}
	}
}

func TestReconcileDrainNilObservationKeepsActive(t *testing.T) {
	lastChanged := drainNow.Add(-time.Hour)
	expired := DrainingEntry{Prefix: prefixB, DeprecatedAt: drainNow.Add(-20 * time.Minute), ExpiresAt: drainNow.Add(-5 * time.Minute)}
	valid := DrainingEntry{Prefix: prefixC, DeprecatedAt: drainNow.Add(-10 * time.Minute), ExpiresAt: drainNow.Add(5 * time.Minute)}

	tests := []struct {
		name       string
		cur        DrainState
		want       DrainState
		wantChange bool
	}{
		{
			name:       "keeps active and prunes expired entries",
			cur:        DrainState{Active: new(prefixA), LastChanged: lastChanged, Draining: []DrainingEntry{expired, valid}},
			want:       DrainState{Active: new(prefixA), LastChanged: lastChanged, Draining: []DrainingEntry{valid}},
			wantChange: true,
		},
		{
			name: "keeps active when nothing expired",
			cur:  DrainState{Active: new(prefixA), LastChanged: lastChanged, Draining: []DrainingEntry{valid}},
			want: DrainState{Active: new(prefixA), LastChanged: lastChanged, Draining: []DrainingEntry{valid}},
		},
		{
			name: "keeps active when nothing is draining",
			cur:  DrainState{Active: new(prefixA), LastChanged: lastChanged},
			want: DrainState{Active: new(prefixA), LastChanged: lastChanged},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ReconcileDrain(drainNow, tt.cur, nil, drainCfg)

			var wantRequeue *time.Duration
			if len(tt.want.Draining) > 0 {
				wantRequeue = new(5 * time.Minute)
			}
			assertTransition(t, got, tt.want, tt.wantChange, wantRequeue)
			if len(got.State.Draining) > len(tt.cur.Draining) {
				t.Errorf("Draining = %v, want no new entries", got.State.Draining)
			}
		})
	}
}

func TestReconcileDrainZeroDrainDuration(t *testing.T) {
	noDrainCfg := DrainConfig{DrainDuration: 0, MaxDrainingPrefixes: 2}
	valid := DrainingEntry{Prefix: prefixC, DeprecatedAt: drainNow.Add(-10 * time.Minute), ExpiresAt: drainNow.Add(5 * time.Minute)}

	tests := []struct {
		name         string
		cur          DrainState
		want         DrainState
		wantDraining []netip.Prefix
	}{
		{
			name: "switches immediately without draining the old active",
			cur:  DrainState{Active: new(prefixA)},
			want: DrainState{Active: new(prefixB), LastChanged: drainNow},
		},
		{
			name:         "keeps existing draining entries but does not add the old active",
			cur:          DrainState{Active: new(prefixA), Draining: []DrainingEntry{valid}},
			want:         DrainState{Active: new(prefixB), LastChanged: drainNow, Draining: []DrainingEntry{valid}},
			wantDraining: []netip.Prefix{prefixC},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ReconcileDrain(drainNow, tt.cur, new(prefixB), noDrainCfg)

			var wantRequeue *time.Duration
			if len(tt.want.Draining) > 0 {
				wantRequeue = new(5 * time.Minute)
			}
			assertTransition(t, got, tt.want, true, wantRequeue)
			if slices.Contains(drainingPrefixes(got.State), prefixA) {
				t.Errorf("Draining = %v, must not contain the old active prefix %s", got.State.Draining, prefixA)
			}
			if tt.wantDraining != nil {
				if got := drainingPrefixes(got.State); !slices.Equal(got, tt.wantDraining) {
					t.Errorf("Draining = %v, want %v", got, tt.wantDraining)
				}
			}
		})
	}
}

func TestDrainStateActiveBlocks(t *testing.T) {
	tests := []struct {
		name  string
		state DrainState
		want  []netip.Prefix
	}{
		{
			name:  "returns active first and draining newest first",
			state: DrainState{Active: new(prefixA), Draining: []DrainingEntry{{Prefix: prefixC}, {Prefix: prefixB}}},
			want:  []netip.Prefix{prefixA, prefixC, prefixB},
		},
		{
			name:  "returns only draining when active is nil",
			state: DrainState{Draining: []DrainingEntry{{Prefix: prefixC}}},
			want:  []netip.Prefix{prefixC},
		},
		{
			name:  "returns an empty slice for an empty state",
			state: DrainState{},
			want:  nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := tt.state.ActiveBlocks()
			second := tt.state.ActiveBlocks()
			if !slices.Equal(first, tt.want) {
				t.Errorf("ActiveBlocks() = %v, want %v", first, tt.want)
			}
			if !slices.Equal(first, second) {
				t.Errorf("ActiveBlocks() is not deterministic: first = %v, second = %v", first, second)
			}
		})
	}
}

func TestReconcileDrainRequeueAfterUsesEarliestExpiry(t *testing.T) {
	entries := []DrainingEntry{
		{Prefix: prefixB, DeprecatedAt: drainNow.Add(-5 * time.Minute), ExpiresAt: drainNow.Add(8 * time.Minute)},
		{Prefix: prefixD, DeprecatedAt: drainNow.Add(-1 * time.Minute), ExpiresAt: drainNow.Add(5 * time.Minute)},
		{Prefix: prefixC, DeprecatedAt: drainNow.Add(-3 * time.Minute), ExpiresAt: drainNow.Add(3 * time.Minute)},
	}
	cur := DrainState{Active: new(prefixA), Draining: entries}

	got := ReconcileDrain(drainNow, cur, new(prefixA), drainCfg)

	assertRequeueAfter(t, got.RequeueAfter, new(3*time.Minute))
	if got.Changed {
		t.Errorf("Changed = %t, want false", got.Changed)
	}
	wantOrder := []netip.Prefix{prefixD, prefixC, prefixB}
	if gotOrder := drainingPrefixes(got.State); !slices.Equal(gotOrder, wantOrder) {
		t.Errorf("Draining = %v, want %v sorted newest first", gotOrder, wantOrder)
	}
}
