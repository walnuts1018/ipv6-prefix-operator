// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// PrefixSourceType is the kind of host network observation used to discover the
// dynamic IPv6 prefix.
type PrefixSourceType string

const (
	// PrefixSourceNetlink observes addresses from the kernel routing table.
	PrefixSourceNetlink PrefixSourceType = "Netlink"
	// PrefixSourceRouterAdvertisement observes prefixes from ICMPv6 router advertisements.
	PrefixSourceRouterAdvertisement PrefixSourceType = "RouterAdvertisement"
)

// PrefixSourceSpec configures how the dynamic prefix is observed on the host.
type PrefixSourceSpec struct {
	// Type selects the observation mechanism.
	// +kubebuilder:validation:Enum=Netlink;RouterAdvertisement
	// +kubebuilder:default=Netlink
	// +optional
	Type PrefixSourceType `json:"type,omitempty"`

	// Interface is the host network interface name to observe (e.g. "eth0", "enp1s0").
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=15
	Interface string `json:"interface"`

	// ParentPrefixLength masks the observed prefix up to a shorter parent prefix
	// (e.g. set 56 when the host interface receives a /64 from an ISP-delegated /56).
	// If omitted, the observed prefix length is used as-is.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=64
	// +optional
	ParentPrefixLength *int32 `json:"parentPrefixLength,omitempty"`

	// ExcludePrefixes lists IPv6 CIDRs to ignore during observation
	// (e.g. static management ranges).
	// +optional
	ExcludePrefixes []string `json:"excludePrefixes,omitempty"`
}

// PrefixTransitionSpec configures how prefix changes are drained.
type PrefixTransitionSpec struct {
	// DrainDuration keeps the previous prefix active alongside the new prefix for
	// graceful draining. Set "0s" to disable draining and switch immediately.
	// +kubebuilder:default="10m"
	// +optional
	DrainDuration metav1.Duration `json:"drainDuration,omitempty"`

	// MaxDrainingPrefixes caps how many historical prefixes are retained simultaneously.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=5
	// +kubebuilder:default=2
	// +optional
	MaxDrainingPrefixes int32 `json:"maxDrainingPrefixes,omitempty"`
}

// DynamicPrefixSpec defines the desired state of DynamicPrefix.
type DynamicPrefixSpec struct {
	Source PrefixSourceSpec `json:"source"`

	// +optional
	Transition PrefixTransitionSpec `json:"transition,omitempty"`
}

// DrainingPrefix is a previously active prefix that is still served until it expires.
type DrainingPrefix struct {
	// Prefix is the canonical IPv6 prefix string.
	Prefix string `json:"prefix"`

	// DeprecatedAt is when the prefix stopped being the active prefix.
	DeprecatedAt metav1.Time `json:"deprecatedAt"`

	// ExpiresAt is when the prefix may be removed from the targets.
	ExpiresAt metav1.Time `json:"expiresAt"`
}

// DynamicPrefixStatus defines the observed state of DynamicPrefix.
type DynamicPrefixStatus struct {
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// CurrentPrefix is the canonical IPv6 prefix string (e.g. "240b:10:abcd:1200::/56").
	// +optional
	CurrentPrefix string `json:"currentPrefix,omitempty"`

	// +optional
	LastChangedTime *metav1.Time `json:"lastChangedTime,omitempty"`

	// +optional
	DrainingPrefixes []DrainingPrefix `json:"drainingPrefixes,omitempty"`

	// +optional
	DrainingCount int32 `json:"drainingCount,omitempty"`

	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=dpfx
// +kubebuilder:printcolumn:name="Prefix",type=string,JSONPath=`.status.currentPrefix`
// +kubebuilder:printcolumn:name="Draining",type=integer,JSONPath=`.status.drainingCount`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// DynamicPrefix observes a dynamic IPv6 prefix on the host and exposes it with
// draining-aware status for downstream consumers.
type DynamicPrefix struct {
	metav1.TypeMeta `json:",inline"`

	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec DynamicPrefixSpec `json:"spec"`

	// +optional
	Status DynamicPrefixStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// DynamicPrefixList contains a list of DynamicPrefix.
type DynamicPrefixList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []DynamicPrefix `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &DynamicPrefix{}, &DynamicPrefixList{})
		return nil
	})
}
