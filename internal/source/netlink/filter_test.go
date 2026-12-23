// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package netlink

import (
	"net"
	"net/netip"
	"testing"

	"github.com/jsimonetti/rtnetlink/v2"
	"golang.org/x/sys/unix"
)

const testInterfaceIndex uint32 = 7

type addressOption func(*AddressInfo)

func withFlags(flags uint32) addressOption {
	return func(info *AddressInfo) { info.Flags |= flags }
}

func withPreferredLifetime(preferred uint32) addressOption {
	return func(info *AddressInfo) { info.PreferredLifetime = preferred }
}

func withValidLifetime(valid uint32) addressOption {
	return func(info *AddressInfo) { info.ValidLifetime = valid }
}

func withInterfaceIndex(index uint32) addressOption {
	return func(info *AddressInfo) { info.InterfaceIndex = index }
}

func withFamily(family uint8) addressOption {
	return func(info *AddressInfo) { info.Family = family }
}

func withPrefixLength(bits int) addressOption {
	return func(info *AddressInfo) { info.PrefixLength = bits }
}

func testAddress(addr string, opts ...addressOption) AddressInfo {
	info := AddressInfo{
		Family:            uint8(unix.AF_INET6),
		InterfaceIndex:    testInterfaceIndex,
		PrefixLength:      64,
		Address:           netip.MustParseAddr(addr),
		PreferredLifetime: 3600,
		ValidLifetime:     7200,
	}
	for _, opt := range opts {
		opt(&info)
	}
	return info
}

func prefixPtr(s string) *netip.Prefix {
	p := netip.MustParsePrefix(s)
	return &p
}

func prefixString(p *netip.Prefix) string {
	if p == nil {
		return "<nil>"
	}
	return p.String()
}

func TestSelectBestPrefix(t *testing.T) {
	t.Parallel()

	const (
		guaA = "2001:4860::abcd"
		guaB = "2001:4860:1::1"
		guaC = "2400:4051::1"
	)

	tests := []struct {
		name      string
		addresses []AddressInfo
		exclude   []netip.Prefix
		want      *netip.Prefix
	}{
		{
			name:      "preferred global unicast address is masked to its prefix",
			addresses: []AddressInfo{testAddress(guaA)},
			want:      prefixPtr("2001:4860::/64"),
		},
		{
			name:      "temporary address is ignored",
			addresses: []AddressInfo{testAddress(guaA, withFlags(ifaFTemporary))},
		},
		{
			name:      "tentative address is ignored",
			addresses: []AddressInfo{testAddress(guaA, withFlags(ifaFTentative))},
		},
		{
			name:      "dadfailed address is ignored",
			addresses: []AddressInfo{testAddress(guaA, withFlags(ifaFDadFailed))},
		},
		{
			name:      "deprecated address is ignored",
			addresses: []AddressInfo{testAddress(guaA, withFlags(ifaFDeprecated))},
		},
		{
			name:      "address without valid lifetime is ignored",
			addresses: []AddressInfo{testAddress(guaA, withValidLifetime(0))},
		},
		{
			name:      "address without preferred lifetime is ignored",
			addresses: []AddressInfo{testAddress(guaA, withPreferredLifetime(0))},
		},
		{
			name:      "excluded prefix is ignored while others remain",
			addresses: []AddressInfo{testAddress(guaA), testAddress(guaC)},
			exclude:   []netip.Prefix{netip.MustParsePrefix("2001:4860::/32")},
			want:      prefixPtr("2400:4051::/64"),
		},
		{
			name:      "all addresses excluded yields nil",
			addresses: []AddressInfo{testAddress(guaA)},
			exclude:   []netip.Prefix{netip.MustParsePrefix("2001:4860::/32")},
		},
		{
			name: "largest preferred lifetime wins",
			addresses: []AddressInfo{
				testAddress(guaA, withPreferredLifetime(100)),
				testAddress(guaB, withPreferredLifetime(3600)),
				testAddress(guaC, withPreferredLifetime(500)),
			},
			want: prefixPtr("2001:4860:1::/64"),
		},
		{
			name: "equal preferred lifetime picks lexicographically smallest prefix regardless of order",
			addresses: []AddressInfo{
				testAddress(guaB, withPreferredLifetime(3600)),
				testAddress(guaA, withPreferredLifetime(3600)),
			},
			want: prefixPtr("2001:4860::/64"),
		},
		{
			name:      "address on another interface is ignored",
			addresses: []AddressInfo{testAddress(guaA, withInterfaceIndex(testInterfaceIndex+1))},
		},
		{
			name:      "non IPv6 family is ignored",
			addresses: []AddressInfo{testAddress(guaA, withFamily(uint8(unix.AF_INET)))},
		},
		{
			name:      "link local address is ignored",
			addresses: []AddressInfo{testAddress("fe80::1")},
		},
		{
			name:      "documentation address is ignored",
			addresses: []AddressInfo{testAddress("2001:db8::1")},
		},
		{
			name: "no candidates yields nil",
		},
		{
			name: "0xffffffff is the maximum preferred lifetime",
			addresses: []AddressInfo{
				testAddress(guaA, withPreferredLifetime(1000)),
				testAddress(guaB, withPreferredLifetime(0xFFFFFFFF)),
			},
			want: prefixPtr("2001:4860:1::/64"),
		},
		{
			name: "0xffffffff ties are broken lexicographically",
			addresses: []AddressInfo{
				testAddress(guaB, withPreferredLifetime(0xFFFFFFFF)),
				testAddress(guaA, withPreferredLifetime(0xFFFFFFFF)),
			},
			want: prefixPtr("2001:4860::/64"),
		},
		{
			name:      "invalid prefix length is ignored",
			addresses: []AddressInfo{testAddress(guaA, withPrefixLength(200))},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := SelectBestPrefix(tt.addresses, testInterfaceIndex, tt.exclude)
			if !prefixEqual(got, tt.want) {
				t.Fatalf("SelectBestPrefix() = %s, want %s", prefixString(got), prefixString(tt.want))
			}
		})
	}
}

func TestAddressInfoFromMessage(t *testing.T) {
	t.Parallel()

	msg := rtnetlink.AddressMessage{
		Family:       uint8(unix.AF_INET6),
		PrefixLength: 64,
		Flags:        uint8(ifaFTemporary),
		Index:        testInterfaceIndex,
		Attributes: &rtnetlink.AddressAttributes{
			Address: net.ParseIP("2001:4860::1"),
			Flags:   ifaFDeprecated,
			CacheInfo: rtnetlink.CacheInfo{
				Preferred: 1800,
				Valid:     3600,
			},
		},
	}

	got := AddressInfoFromMessage(msg)
	want := AddressInfo{
		Family:            uint8(unix.AF_INET6),
		InterfaceIndex:    testInterfaceIndex,
		Flags:             ifaFTemporary | ifaFDeprecated,
		PrefixLength:      64,
		Address:           netip.MustParseAddr("2001:4860::1"),
		PreferredLifetime: 1800,
		ValidLifetime:     3600,
	}
	if got != want {
		t.Fatalf("AddressInfoFromMessage() = %+v, want %+v", got, want)
	}

	if got := AddressInfoFromMessage(rtnetlink.AddressMessage{Family: uint8(unix.AF_INET6)}); got.Address.IsValid() {
		t.Fatalf("AddressInfoFromMessage() without attributes has address %s, want invalid", got.Address)
	}
}
