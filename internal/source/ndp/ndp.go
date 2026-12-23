// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

// Package ndp observes IPv6 prefixes from Router Advertisement messages.
//
// Using this Source requires CAP_NET_RAW (or root) because it opens a raw
// ICMPv6 socket; the netlink Source does not.
package ndp

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"time"

	"github.com/mdlayher/ndp"

	"github.com/walnuts1018/ipv6-prefix-operator/internal/domain"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/source"
)

var (
	// allNodes receives router advertisements.
	allNodes = netip.MustParseAddr("ff02::1")
	// allRouters receives router solicitations.
	allRouters = netip.MustParseAddr("ff02::2")
)

// Config configures an ndp Source.
type Config struct {
	// Interface is the network interface whose router advertisements are
	// observed.
	Interface string
	// ExcludePrefixes lists prefixes that must never be reported.
	ExcludePrefixes []netip.Prefix
}

// Source observes IPv6 prefixes through Router Advertisements.
type Source struct {
	cfg Config
}

// New returns an ndp Source for cfg.
func New(cfg Config) *Source { return &Source{cfg: cfg} }

var _ source.Source = (*Source)(nil)

// Watch implements source.Source.
func (s *Source) Watch(ctx context.Context) (<-chan *netip.Prefix, error) {
	ifi, err := net.InterfaceByName(s.cfg.Interface)
	if err != nil {
		return nil, fmt.Errorf("look up interface %q: %w", s.cfg.Interface, err)
	}
	conn, _, err := ndp.Listen(ifi, ndp.LinkLocal)
	if err != nil {
		return nil, fmt.Errorf("listen for NDP on %q: %w", s.cfg.Interface, err)
	}
	// Router advertisements are sent to the all-nodes multicast address.
	if err := conn.JoinGroup(allNodes); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("join all-nodes multicast group: %w", err)
	}

	out := make(chan *netip.Prefix, 1)
	go s.watch(ctx, conn, out)
	return out, nil
}

func (s *Source) watch(ctx context.Context, conn *ndp.Conn, out chan<- *netip.Prefix) {
	defer close(out)
	defer func() { _ = conn.Close() }()

	// ReadFrom blocks on the socket, so closing the conn on cancellation is
	// what lets the loop below observe ctx.Done.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	// A router solicitation at startup makes routers answer with an immediate
	// RA instead of waiting for the next periodic advertisement.
	if err := conn.WriteTo(&ndp.RouterSolicitation{}, nil, allRouters); err != nil {
		return
	}

	var current *netip.Prefix
	for {
		msg, _, _, err := conn.ReadFrom()
		if err != nil {
			return
		}
		ra, ok := msg.(*ndp.RouterAdvertisement)
		if !ok {
			continue
		}
		next, ok := s.selectPrefix(ra)
		if !ok {
			// An RA without prefix information says nothing about the
			// prefixes currently in use.
			continue
		}
		if prefixEqual(current, next) {
			continue
		}
		current = next
		select {
		case out <- current:
		case <-ctx.Done():
			return
		}
	}
}

// selectPrefix returns the best preferred prefix advertised by ra. The second
// return value is false when ra carries no prefix information option at all.
func (s *Source) selectPrefix(ra *ndp.RouterAdvertisement) (*netip.Prefix, bool) {
	var (
		best          *netip.Prefix
		bestPreferred time.Duration
		found         bool
	)
	for _, opt := range ra.Options {
		info, ok := opt.(*ndp.PrefixInformation)
		if !ok {
			continue
		}
		found = true
		if !domain.IsValidGlobalUnicast(info.Prefix) || info.PreferredLifetime <= 0 {
			continue
		}
		if isExcluded(info.Prefix, s.cfg.ExcludePrefixes) {
			continue
		}
		prefix := netip.PrefixFrom(info.Prefix, int(info.PrefixLength)).Masked()
		if !prefix.IsValid() {
			continue
		}
		if best == nil || info.PreferredLifetime > bestPreferred ||
			(info.PreferredLifetime == bestPreferred && prefix.Compare(*best) < 0) {
			best = &prefix
			bestPreferred = info.PreferredLifetime
		}
	}
	return best, found
}

func isExcluded(addr netip.Addr, excludePrefixes []netip.Prefix) bool {
	for _, exclude := range excludePrefixes {
		if exclude.Contains(addr) {
			return true
		}
	}
	return false
}

func prefixEqual(a, b *netip.Prefix) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
