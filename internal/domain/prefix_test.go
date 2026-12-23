// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package domain

import (
	"net/netip"
	"testing"
)

func TestDeriveSubnet(t *testing.T) {
	tests := []struct {
		name       string
		parent     netip.Prefix
		subnetID   uint64
		targetBits int
		want       netip.Prefix
		wantErr    bool
	}{
		{
			name:       "carves subnet ID 0x00 out of a /56 into a /64",
			parent:     netip.MustParsePrefix("240b:10:abcd:1200::/56"),
			subnetID:   0x00,
			targetBits: 64,
			want:       netip.MustParsePrefix("240b:10:abcd:1200::/64"),
		},
		{
			name:       "carves subnet ID 0xf0 out of a /56 into a /64",
			parent:     netip.MustParsePrefix("240b:10:abcd:1200::/56"),
			subnetID:   0xf0,
			targetBits: 64,
			want:       netip.MustParsePrefix("240b:10:abcd:12f0::/64"),
		},
		{
			name:       "carves subnet ID 0xf1 out of a /56 into a /64",
			parent:     netip.MustParsePrefix("240b:10:abcd:1200::/56"),
			subnetID:   0xf1,
			targetBits: 64,
			want:       netip.MustParsePrefix("240b:10:abcd:12f1::/64"),
		},
		{
			name:       "carves subnet ID 0xff out of a /56 into a /64",
			parent:     netip.MustParsePrefix("240b:10:abcd:1200::/56"),
			subnetID:   0xff,
			targetBits: 64,
			want:       netip.MustParsePrefix("240b:10:abcd:12ff::/64"),
		},
		{
			name:       "carves subnet ID 0x1234 out of a /48 into a /64",
			parent:     netip.MustParsePrefix("240b:10:abcd::/48"),
			subnetID:   0x1234,
			targetBits: 64,
			want:       netip.MustParsePrefix("240b:10:abcd:1234::/64"),
		},
		{
			name:       "spreads a 64-bit subnet ID across both halves for a /32 to /96 derivation",
			parent:     netip.MustParsePrefix("240b:10::/32"),
			subnetID:   0x123456789abcdef0,
			targetBits: 96,
			want:       netip.MustParsePrefix("240b:10:1234:5678:9abc:def0::/96"),
		},
		{
			name:       "handles delta greater than 64 bits for a /16 to /96 derivation",
			parent:     netip.MustParsePrefix("240b::/16"),
			subnetID:   0x123456789abcdef0,
			targetBits: 96,
			want:       netip.MustParsePrefix("240b:0:1234:5678:9abc:def0::/96"),
		},
		{
			name:       "carves a /128 out of a /120",
			parent:     netip.MustParsePrefix("240b:10:abcd:1200::/120"),
			subnetID:   0xab,
			targetBits: 128,
			want:       netip.MustParsePrefix("240b:10:abcd:1200::ab/128"),
		},
		{
			name:       "rejects subnet ID that does not fit in 8 bits",
			parent:     netip.MustParsePrefix("240b:10:abcd:1200::/56"),
			subnetID:   0x100,
			targetBits: 64,
			wantErr:    true,
		},
		{
			name:       "rejects subnet ID that does not fit in 8 bits for a /128 target",
			parent:     netip.MustParsePrefix("240b:10:abcd:1200::/120"),
			subnetID:   0x100,
			targetBits: 128,
			wantErr:    true,
		},
		{
			name:       "rejects target equal to parent length",
			parent:     netip.MustParsePrefix("240b:10:abcd:1200::/64"),
			subnetID:   0,
			targetBits: 64,
			wantErr:    true,
		},
		{
			name:       "rejects target shorter than parent length",
			parent:     netip.MustParsePrefix("240b:10:abcd:1200::/64"),
			subnetID:   0,
			targetBits: 48,
			wantErr:    true,
		},
		{
			name:       "rejects target longer than 128 bits",
			parent:     netip.MustParsePrefix("240b:10:abcd:1200::/56"),
			subnetID:   0,
			targetBits: 129,
			wantErr:    true,
		},
		{
			name:       "rejects an invalid parent prefix",
			parent:     netip.Prefix{},
			subnetID:   0,
			targetBits: 64,
			wantErr:    true,
		},
		{
			name:       "rejects an IPv4 parent prefix",
			parent:     netip.MustParsePrefix("192.0.2.0/24"),
			subnetID:   0,
			targetBits: 64,
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DeriveSubnet(tt.parent, tt.subnetID, tt.targetBits)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("DeriveSubnet(%s, %#x, %d) = %s, want an error", tt.parent, tt.subnetID, tt.targetBits, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("DeriveSubnet(%s, %#x, %d) returned an unexpected error: %v", tt.parent, tt.subnetID, tt.targetBits, err)
			}
			if got != tt.want {
				t.Errorf("DeriveSubnet(%s, %#x, %d) = %s, want %s", tt.parent, tt.subnetID, tt.targetBits, got, tt.want)
			}
		})
	}
}

func TestExtractParent(t *testing.T) {
	tests := []struct {
		name       string
		observed   netip.Prefix
		parentBits int
		want       netip.Prefix
		wantErr    bool
	}{
		{
			name:       "masks a /64 down to a /56",
			observed:   netip.MustParsePrefix("240b:10:abcd:12f3::/64"),
			parentBits: 56,
			want:       netip.MustParsePrefix("240b:10:abcd:1200::/56"),
		},
		{
			name:       "keeps the prefix when parentBits equals observed bits",
			observed:   netip.MustParsePrefix("240b:10:abcd:12f3::/64"),
			parentBits: 64,
			want:       netip.MustParsePrefix("240b:10:abcd:12f3::/64"),
		},
		{
			name:       "allows parentBits of 1",
			observed:   netip.MustParsePrefix("8000::1234/64"),
			parentBits: 1,
			want:       netip.MustParsePrefix("8000::/1"),
		},
		{
			name:       "rejects parentBits of 0",
			observed:   netip.MustParsePrefix("240b:10:abcd:12f3::/64"),
			parentBits: 0,
			wantErr:    true,
		},
		{
			name:       "rejects parentBits greater than observed bits",
			observed:   netip.MustParsePrefix("240b:10:abcd:1200::/56"),
			parentBits: 64,
			wantErr:    true,
		},
		{
			name:       "rejects an invalid observed prefix",
			observed:   netip.Prefix{},
			parentBits: 56,
			wantErr:    true,
		},
		{
			name:       "rejects an IPv4 observed prefix",
			observed:   netip.MustParsePrefix("192.0.2.0/24"),
			parentBits: 16,
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ExtractParent(tt.observed, tt.parentBits)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ExtractParent(%s, %d) = %s, want an error", tt.observed, tt.parentBits, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ExtractParent(%s, %d) returned an unexpected error: %v", tt.observed, tt.parentBits, err)
			}
			if got != tt.want {
				t.Errorf("ExtractParent(%s, %d) = %s, want %s", tt.observed, tt.parentBits, got, tt.want)
			}
		})
	}
}

func TestDeriveRange(t *testing.T) {
	tests := []struct {
		name      string
		parent    netip.Prefix
		start     netip.Addr
		stop      netip.Addr
		wantStart netip.Addr
		wantStop  netip.Addr
		wantErr   bool
	}{
		{
			name:      "ORs host offsets onto the parent",
			parent:    netip.MustParsePrefix("2001:db8:1234:5600::/56"),
			start:     netip.MustParseAddr("::f000:0:0:0"),
			stop:      netip.MustParseAddr("::ffff:ffff:ffff:ffff"),
			wantStart: netip.MustParseAddr("2001:db8:1234:5600:f000::"),
			wantStop:  netip.MustParseAddr("2001:db8:1234:5600:ffff:ffff:ffff:ffff"),
		},
		{
			name:    "rejects a start offset with bits outside the host part",
			parent:  netip.MustParsePrefix("2001:db8:1234:5600::/56"),
			start:   netip.MustParseAddr("100::"),
			stop:    netip.MustParseAddr("::ffff"),
			wantErr: true,
		},
		{
			name:    "rejects a stop offset with bits outside the host part",
			parent:  netip.MustParsePrefix("2001:db8:1234:5600::/56"),
			start:   netip.MustParseAddr("::1"),
			stop:    netip.MustParseAddr("100::"),
			wantErr: true,
		},
		{
			name:    "rejects a start offset greater than the stop offset",
			parent:  netip.MustParsePrefix("2001:db8:1234:5600::/56"),
			start:   netip.MustParseAddr("::ffff"),
			stop:    netip.MustParseAddr("::1"),
			wantErr: true,
		},
		{
			name:    "rejects an IPv4 start offset",
			parent:  netip.MustParsePrefix("2001:db8:1234:5600::/56"),
			start:   netip.MustParseAddr("192.0.2.1"),
			stop:    netip.MustParseAddr("::1"),
			wantErr: true,
		},
		{
			name:    "rejects an IPv4 stop offset",
			parent:  netip.MustParsePrefix("2001:db8:1234:5600::/56"),
			start:   netip.MustParseAddr("::1"),
			stop:    netip.MustParseAddr("192.0.2.1"),
			wantErr: true,
		},
		{
			name:    "rejects an invalid parent prefix",
			parent:  netip.Prefix{},
			start:   netip.MustParseAddr("::1"),
			stop:    netip.MustParseAddr("::2"),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DeriveRange(tt.parent, tt.start, tt.stop)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("DeriveRange(%s, %s, %s) = %s, want an error", tt.parent, tt.start, tt.stop, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("DeriveRange(%s, %s, %s) returned an unexpected error: %v", tt.parent, tt.start, tt.stop, err)
			}
			if got.CIDR != nil {
				t.Fatalf("DeriveRange(%s, %s, %s).CIDR = %s, want nil", tt.parent, tt.start, tt.stop, *got.CIDR)
			}
			if got.Start == nil || got.Stop == nil {
				t.Fatalf("DeriveRange(%s, %s, %s) = %+v, want both Start and Stop set", tt.parent, tt.start, tt.stop, got)
			}
			if *got.Start != tt.wantStart {
				t.Errorf("DeriveRange(%s, %s, %s).Start = %s, want %s", tt.parent, tt.start, tt.stop, *got.Start, tt.wantStart)
			}
			if *got.Stop != tt.wantStop {
				t.Errorf("DeriveRange(%s, %s, %s).Stop = %s, want %s", tt.parent, tt.start, tt.stop, *got.Stop, tt.wantStop)
			}
		})
	}
}

func TestIsValidGlobalUnicast(t *testing.T) {
	tests := []struct {
		name string
		addr netip.Addr
		want bool
	}{
		{
			name: "accepts a global unicast address",
			addr: netip.MustParseAddr("240b::1"),
			want: true,
		},
		{
			name: "rejects a documentation address",
			addr: netip.MustParseAddr("2001:db8::1"),
			want: false,
		},
		{
			name: "rejects a second documentation range",
			addr: netip.MustParseAddr("3fff::1"),
			want: false,
		},
		{
			name: "rejects a Teredo address",
			addr: netip.MustParseAddr("2001::1"),
			want: false,
		},
		{
			name: "rejects a 6to4 address",
			addr: netip.MustParseAddr("2002::1"),
			want: false,
		},
		{
			name: "rejects a link-local address",
			addr: netip.MustParseAddr("fe80::1"),
			want: false,
		},
		{
			name: "rejects an IPv4-mapped IPv6 address",
			addr: netip.MustParseAddr("::ffff:192.0.2.1"),
			want: false,
		},
		{
			name: "rejects an IPv4 address",
			addr: netip.MustParseAddr("192.0.2.1"),
			want: false,
		},
		{
			name: "rejects an invalid address",
			addr: netip.Addr{},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsValidGlobalUnicast(tt.addr); got != tt.want {
				t.Errorf("IsValidGlobalUnicast(%s) = %t, want %t", tt.addr, got, tt.want)
			}
		})
	}
}
