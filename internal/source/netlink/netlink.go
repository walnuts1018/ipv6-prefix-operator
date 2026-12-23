// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

// Package netlink observes IPv6 prefixes from rtnetlink address events.
package netlink

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"time"

	"github.com/jsimonetti/rtnetlink/v2"
	mnetlink "github.com/mdlayher/netlink"

	"github.com/walnuts1018/ipv6-prefix-operator/internal/source"
)

// Linux rtnetlink constants used by this package. golang.org/x/sys/unix
// declares them only on Linux, so they are repeated here to keep the package
// buildable on other hosts where the netlink socket cannot be used anyway.
const (
	netlinkRoute      = 0x0
	rtmNewAddr        = 0x14
	rtmDelAddr        = 0x15
	rtnlgrpIPv6IfAddr = 0x9
)

const debounceDelay = 500 * time.Millisecond

// Config configures a netlink Source.
type Config struct {
	// Interface is the network interface whose IPv6 addresses are observed.
	Interface string
	// ExcludePrefixes lists prefixes that must never be reported.
	ExcludePrefixes []netip.Prefix
}

// Source observes IPv6 addresses through rtnetlink.
type Source struct {
	cfg Config
}

// New returns a netlink Source for cfg.
func New(cfg Config) *Source { return &Source{cfg: cfg} }

var _ source.Source = (*Source)(nil)

// Watch implements source.Source.
func (s *Source) Watch(ctx context.Context) (<-chan *netip.Prefix, error) {
	ifi, err := net.InterfaceByName(s.cfg.Interface)
	if err != nil {
		return nil, fmt.Errorf("look up interface %q: %w", s.cfg.Interface, err)
	}

	// Address events and address dumps use separate sockets: multicast
	// events queued on a socket would otherwise be interleaved with the dump
	// replies that rtnetlink expects to read.
	events, err := mnetlink.Dial(netlinkRoute, nil)
	if err != nil {
		return nil, fmt.Errorf("dial netlink route socket: %w", err)
	}
	if err := events.JoinGroup(rtnlgrpIPv6IfAddr); err != nil {
		_ = events.Close()
		return nil, fmt.Errorf("join RTNLGRP_IPV6_IFADDR: %w", err)
	}
	addrConn, err := rtnetlink.Dial(nil)
	if err != nil {
		_ = events.Close()
		return nil, fmt.Errorf("dial rtnetlink: %w", err)
	}

	out := make(chan *netip.Prefix, 1)
	go s.watch(ctx, uint32(ifi.Index), events, addrConn, out)
	return out, nil
}

func (s *Source) watch(ctx context.Context, ifaceIndex uint32, events *mnetlink.Conn, addrConn *rtnetlink.Conn, out chan<- *netip.Prefix) {
	defer close(out)
	defer func() { _ = addrConn.Close() }()
	defer func() { _ = events.Close() }()

	// evaluate re-reads the full address list instead of trusting the event
	// payload, so a burst of RTM_NEWADDR/RTM_DELADDR messages always converges
	// on the current kernel state.
	evaluate := func() (*netip.Prefix, error) {
		msgs, err := addrConn.Address.List()
		if err != nil {
			return nil, fmt.Errorf("list interface addresses: %w", err)
		}
		infos := make([]AddressInfo, 0, len(msgs))
		for _, msg := range msgs {
			infos = append(infos, AddressInfoFromMessage(msg))
		}
		return SelectBestPrefix(infos, ifaceIndex, s.cfg.ExcludePrefixes), nil
	}

	send := func(prefix *netip.Prefix) bool {
		select {
		case out <- prefix:
			return true
		case <-ctx.Done():
			return false
		}
	}

	// Emit the current state immediately instead of waiting for the next RA.
	current, err := evaluate()
	if err != nil {
		return
	}
	if !send(current) {
		return
	}

	// Read events in a separate goroutine so this goroutine can debounce them
	// with a timer in a select.
	addressEvents := make(chan struct{}, 1)
	go func() {
		for {
			msgs, err := events.Receive()
			if err != nil {
				return
			}
			if !hasAddressEvent(msgs) {
				continue
			}
			select {
			case addressEvents <- struct{}{}:
			default:
			}
		}
	}()

	var (
		timer  *time.Timer
		timerC <-chan time.Time
	)
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-addressEvents:
			if timer == nil {
				timer = time.NewTimer(debounceDelay)
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(debounceDelay)
			}
			timerC = timer.C
		case <-timerC:
			timerC = nil
			next, err := evaluate()
			if err != nil {
				return
			}
			if prefixEqual(current, next) {
				continue
			}
			current = next
			if !send(current) {
				return
			}
		}
	}
}

func hasAddressEvent(msgs []mnetlink.Message) bool {
	for _, msg := range msgs {
		if msg.Header.Type == rtmNewAddr || msg.Header.Type == rtmDelAddr {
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
