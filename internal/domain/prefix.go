// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

// Package domain contains the pure IPv6 prefix arithmetic and drain state
// machine shared by the controllers. It depends only on the Go standard
// library so the algorithms can be tested in isolation.
package domain

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
)

// IPBlock is either a CIDR block (CIDR set) or an address range (Start/Stop
// set). Exactly one representation is populated.
type IPBlock struct {
	CIDR  *netip.Prefix
	Start *netip.Addr
	Stop  *netip.Addr
}

// String returns a stable representation used for status and logging.
func (b IPBlock) String() string {
	switch {
	case b.CIDR != nil:
		return b.CIDR.String()
	case b.Start != nil && b.Stop != nil:
		return b.Start.String() + "-" + b.Stop.String()
	default:
		return ""
	}
}

var (
	globalUnicastPrefix = netip.MustParsePrefix("2000::/3")
	reservedPrefixes    = []netip.Prefix{
		netip.MustParsePrefix("2001:db8::/32"), // Documentation (RFC 3849)
		netip.MustParsePrefix("3fff::/20"),     // Documentation (RFC 9637)
		netip.MustParsePrefix("2001::/32"),     // Teredo (RFC 4380)
		netip.MustParsePrefix("2002::/16"),     // 6to4 (RFC 3056)
	}
)

// IsValidGlobalUnicast reports whether addr is a non-4-in-6 IPv6 global unicast
// address that is not part of a documentation, Teredo or 6to4 range.
func IsValidGlobalUnicast(addr netip.Addr) bool {
	if !addr.IsValid() || !addr.Is6() || addr.Is4In6() {
		return false
	}
	if !globalUnicastPrefix.Contains(addr) {
		return false
	}
	for _, reserved := range reservedPrefixes {
		if reserved.Contains(addr) {
			return false
		}
	}
	return true
}

// ExtractParent masks observed down to parentBits.
func ExtractParent(observed netip.Prefix, parentBits int) (netip.Prefix, error) {
	if !observed.IsValid() || !isIPv6Prefix(observed) {
		return netip.Prefix{}, fmt.Errorf("observed prefix %q is not a valid IPv6 prefix", observed)
	}
	if parentBits < 1 || parentBits > observed.Bits() {
		return netip.Prefix{}, fmt.Errorf("parent prefix length %d must be between 1 and %d", parentBits, observed.Bits())
	}
	return netip.PrefixFrom(observed.Addr(), parentBits).Masked(), nil
}

// DeriveSubnet carves the subnetBits-wide subnet with index subnetID out of
// parent. It returns the subnet masked to targetBits.
func DeriveSubnet(parent netip.Prefix, subnetID uint64, targetBits int) (netip.Prefix, error) {
	if !parent.IsValid() || !isIPv6Prefix(parent) {
		return netip.Prefix{}, fmt.Errorf("parent prefix %q is not a valid IPv6 prefix", parent)
	}
	if targetBits > 128 {
		return netip.Prefix{}, fmt.Errorf("target prefix length %d exceeds 128", targetBits)
	}
	if parent.Bits() >= targetBits {
		return netip.Prefix{}, fmt.Errorf("target prefix length %d must be greater than parent prefix length %d", targetBits, parent.Bits())
	}
	delta := targetBits - parent.Bits()
	if delta < 64 && subnetID >= uint64(1)<<delta {
		return netip.Prefix{}, fmt.Errorf("subnet ID %d does not fit in %d bits", subnetID, delta)
	}

	base := parent.Masked().Addr().As16()
	hi := binary.BigEndian.Uint64(base[0:8])
	lo := binary.BigEndian.Uint64(base[8:16])

	shift := 128 - targetBits
	if shift >= 64 {
		hi |= subnetID << (shift - 64)
	} else {
		lo |= subnetID << shift
		if shift > 0 {
			hi |= subnetID >> (64 - shift)
		}
	}

	var out [16]byte
	binary.BigEndian.PutUint64(out[0:8], hi)
	binary.BigEndian.PutUint64(out[8:16], lo)
	return netip.PrefixFrom(netip.AddrFrom16(out), targetBits).Masked(), nil
}

// DeriveRange ORs host-bit offsets onto parent and returns the resulting
// address range.
func DeriveRange(parent netip.Prefix, startOffset, stopOffset netip.Addr) (IPBlock, error) {
	if !parent.IsValid() || !isIPv6Prefix(parent) {
		return IPBlock{}, fmt.Errorf("parent prefix %q is not a valid IPv6 prefix", parent)
	}
	if !startOffset.IsValid() || !startOffset.Is6() || startOffset.Is4In6() {
		return IPBlock{}, fmt.Errorf("start offset %q is not a valid IPv6 address", startOffset)
	}
	if !stopOffset.IsValid() || !stopOffset.Is6() || stopOffset.Is4In6() {
		return IPBlock{}, fmt.Errorf("stop offset %q is not a valid IPv6 address", stopOffset)
	}
	if !isHostOnlyOffset(parent, startOffset) {
		return IPBlock{}, fmt.Errorf("start offset %q sets bits outside the host part of %s", startOffset, parent)
	}
	if !isHostOnlyOffset(parent, stopOffset) {
		return IPBlock{}, fmt.Errorf("stop offset %q sets bits outside the host part of %s", stopOffset, parent)
	}

	base := parent.Masked().Addr().As16()
	start := orAddr(base, startOffset.As16())
	stop := orAddr(base, stopOffset.As16())
	if start.Compare(stop) > 0 {
		return IPBlock{}, errors.New("start offset must not be greater than stop offset")
	}
	return IPBlock{Start: &start, Stop: &stop}, nil
}

func isIPv6Prefix(prefix netip.Prefix) bool {
	return prefix.Addr().Is6() && !prefix.Addr().Is4In6()
}

func isHostOnlyOffset(parent netip.Prefix, offset netip.Addr) bool {
	offset16 := offset.As16()
	for i := range offset16 {
		mask := byte(0xff)
		if bit := i * 8; bit >= parent.Bits() {
			mask = 0
		} else if remaining := parent.Bits() - bit; remaining < 8 {
			mask = byte(0xff << (8 - remaining))
		}
		if offset16[i]&mask != 0 {
			return false
		}
	}
	return true
}

func orAddr(base, offset [16]byte) netip.Addr {
	var out [16]byte
	for i := range base {
		out[i] = base[i] | offset[i]
	}
	return netip.AddrFrom16(out)
}
