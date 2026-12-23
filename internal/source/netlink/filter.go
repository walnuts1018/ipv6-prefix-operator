// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package netlink

import (
	"net/netip"

	"github.com/jsimonetti/rtnetlink/v2"
	"golang.org/x/sys/unix"

	"github.com/walnuts1018/ipv6-prefix-operator/internal/domain"
)

// Linux IFA_F_* address flags. golang.org/x/sys/unix declares these only on
// Linux, so they are repeated here to keep the package buildable on other
// hosts where the netlink socket cannot be used anyway.
const (
	ifaFTemporary  uint32 = 0x1
	ifaFTentative  uint32 = 0x40
	ifaFDadFailed  uint32 = 0x8
	ifaFDeprecated uint32 = 0x20
)

// AddressInfo is the part of an rtnetlink address entry that prefix selection
// depends on. Tests construct it directly to control flags and lifetimes.
type AddressInfo struct {
	Family            uint8
	InterfaceIndex    uint32
	Flags             uint32
	PrefixLength      int
	Address           netip.Addr
	PreferredLifetime uint32
	ValidLifetime     uint32
}

// AddressInfoFromMessage converts an rtnetlink address message into
// AddressInfo.
func AddressInfoFromMessage(m rtnetlink.AddressMessage) AddressInfo {
	info := AddressInfo{
		Family:         m.Family,
		InterfaceIndex: m.Index,
		Flags:          uint32(m.Flags),
		PrefixLength:   int(m.PrefixLength),
	}
	if m.Attributes == nil {
		return info
	}
	// The kernel reports the extended flag word in IFA_FLAGS, while the 8-bit
	// ifa_flags header field only carries the low bits. OR keeps both.
	info.Flags |= m.Attributes.Flags
	ip := m.Attributes.Address
	if ip == nil {
		ip = m.Attributes.Local
	}
	if addr, ok := netip.AddrFromSlice(ip); ok {
		info.Address = addr
	}
	info.PreferredLifetime = m.Attributes.CacheInfo.Preferred
	info.ValidLifetime = m.Attributes.CacheInfo.Valid
	return info
}

// SelectBestPrefix returns the prefix of the best preferred IPv6 global
// unicast address on interfaceIndex, or nil when there is none.
//
// Addresses are ignored when they are not IPv6, belong to another interface,
// fall inside one of excludePrefixes, carry the temporary, tentative or
// dadfailed flag, or have no valid lifetime left. Among the remaining
// addresses, those that are not deprecated and still have a preferred
// lifetime are candidates; the largest preferred lifetime wins, with the
// lexicographically smallest prefix breaking ties.
func SelectBestPrefix(addresses []AddressInfo, interfaceIndex uint32, excludePrefixes []netip.Prefix) *netip.Prefix {
	var (
		best          *netip.Prefix
		bestPreferred uint32
	)
	for _, info := range addresses {
		if info.Family != uint8(unix.AF_INET6) || info.InterfaceIndex != interfaceIndex {
			continue
		}
		if !domain.IsValidGlobalUnicast(info.Address) {
			continue
		}
		if isExcluded(info.Address, excludePrefixes) {
			continue
		}
		if info.Flags&(ifaFTemporary|ifaFTentative|ifaFDadFailed) != 0 {
			continue
		}
		if info.ValidLifetime == 0 {
			continue
		}
		if info.Flags&ifaFDeprecated != 0 || info.PreferredLifetime == 0 {
			continue
		}

		prefix := netip.PrefixFrom(info.Address, info.PrefixLength).Masked()
		if !prefix.IsValid() {
			continue
		}
		if best != nil {
			if info.PreferredLifetime < bestPreferred {
				continue
			}
			if info.PreferredLifetime == bestPreferred && prefix.Compare(*best) >= 0 {
				continue
			}
		}
		best = &prefix
		bestPreferred = info.PreferredLifetime
	}
	return best
}

func isExcluded(addr netip.Addr, excludePrefixes []netip.Prefix) bool {
	for _, exclude := range excludePrefixes {
		if exclude.Contains(addr) {
			return true
		}
	}
	return false
}
