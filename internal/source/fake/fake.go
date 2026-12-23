// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

// Package fake provides an in-memory Source for controller tests.
package fake

import (
	"context"
	"net/netip"

	"github.com/walnuts1018/ipv6-prefix-operator/internal/source"
)

var _ source.Source = (*Source)(nil)

// Source is a Source whose events are pushed by the test through Events.
type Source struct {
	// Events is delivered to the Watch consumer. A nil value represents "no
	// preferred prefix".
	Events chan *netip.Prefix
	// Err is returned by Watch when set.
	Err error
	// Initial is emitted immediately when Watch starts.
	Initial *netip.Prefix
}

// Watch implements source.Source.
func (f *Source) Watch(ctx context.Context) (<-chan *netip.Prefix, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	if f.Events == nil {
		f.Events = make(chan *netip.Prefix, 16)
	}
	out := make(chan *netip.Prefix)
	go func() {
		defer close(out)
		if f.Initial != nil {
			select {
			case out <- f.Initial:
			case <-ctx.Done():
				return
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-f.Events:
				if !ok {
					return
				}
				select {
				case out <- event:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}
