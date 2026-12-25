// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package gateway

import (
	"net/netip"
	"testing"

	"github.com/walnuts1018/ipv6-prefix-operator/api/v1alpha1"
	"github.com/walnuts1018/ipv6-prefix-operator/internal/domain"
)

func TestBuildAnnotationValue(t *testing.T) {
	prefix1 := netip.MustParsePrefix("240b:11:3e0c:40f0::/64")
	prefix2 := netip.MustParsePrefix("240b:11:3e0c:50f0::/64")
	single := netip.MustParseAddr("240b:11:3e0c:40f0::1")

	tests := []struct {
		name    string
		cfg     *v1alpha1.GatewayAnnotationConfig
		blocks  []domain.IPBlock
		want    string
		wantErr bool
	}{
		{
			name: "static target and derived subnet with host offset",
			cfg: &v1alpha1.GatewayAnnotationConfig{
				Key:           "external-dns-cloudflare.alpha.kubernetes.io/target",
				StaticTargets: []string{"111.100.165.117"},
				HostOffset:    "::1",
			},
			blocks: []domain.IPBlock{{CIDR: &prefix1}, {CIDR: &prefix2}},
			want:   "111.100.165.117,240b:11:3e0c:40f0::1,240b:11:3e0c:50f0::1",
		},
		{
			name: "single address range ignores host offset",
			cfg: &v1alpha1.GatewayAnnotationConfig{
				Key:           "external-dns-cloudflare.alpha.kubernetes.io/target",
				StaticTargets: []string{"111.100.165.117"},
				HostOffset:    "::2",
			},
			blocks: []domain.IPBlock{{Start: &single, Stop: &single}},
			want:   "111.100.165.117,240b:11:3e0c:40f0::1",
		},
		{
			name: "invalid host offset",
			cfg: &v1alpha1.GatewayAnnotationConfig{
				Key:        "external-dns-cloudflare.alpha.kubernetes.io/target",
				HostOffset: "192.0.2.1",
			},
			blocks:  []domain.IPBlock{{CIDR: &prefix1}},
			wantErr: true,
		},
		{
			name: "multi-address range rejected",
			cfg: &v1alpha1.GatewayAnnotationConfig{
				Key: "external-dns-cloudflare.alpha.kubernetes.io/target",
			},
			blocks: []domain.IPBlock{{
				Start: new(netip.MustParseAddr("240b:11:3e0c:40f0::1")),
				Stop:  new(netip.MustParseAddr("240b:11:3e0c:40f0::2")),
			}},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildAnnotationValue(tt.cfg, tt.blocks)
			if (err != nil) != tt.wantErr {
				t.Fatalf("buildAnnotationValue() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Fatalf("buildAnnotationValue() = %q, want %q", got, tt.want)
			}
		})
	}
}
