// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 walnuts1018.

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// PrefixReference references the DynamicPrefix that provides the source prefix.
type PrefixReference struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

// SubnetDerivation carves a subnet out of the parent prefix by subnet index.
type SubnetDerivation struct {
	// SubnetID is the zero-based subnet index carved from the parent prefix
	// (e.g. 241 for 0xf1).
	SubnetID uint64 `json:"subnetID"`

	// PrefixLength is the target prefix length (e.g. 64).
	// Must be strictly greater than the parent prefix length.
	// +kubebuilder:validation:Minimum=2
	// +kubebuilder:validation:Maximum=128
	// +kubebuilder:default=64
	// +optional
	PrefixLength int32 `json:"prefixLength,omitempty"`
}

// AddressRangeDerivation derives an address range from host-bit offsets.
type AddressRangeDerivation struct {
	// StartOffset is a host-bit IPv6 offset (e.g. "::f000:0:0:0").
	// +kubebuilder:validation:MinLength=2
	StartOffset string `json:"startOffset"`

	// StopOffset is a host-bit IPv6 offset (e.g. "::ffff:ffff:ffff:ffff").
	// +kubebuilder:validation:MinLength=2
	StopOffset string `json:"stopOffset"`
}

// DerivationSpec selects exactly one way of deriving address blocks.
// +kubebuilder:validation:XValidation:rule="has(self.subnet) != has(self.addressRange)",message="exactly one of subnet or addressRange must be set"
type DerivationSpec struct {
	// +optional
	Subnet *SubnetDerivation `json:"subnet,omitempty"`

	// +optional
	AddressRange *AddressRangeDerivation `json:"addressRange,omitempty"`
}

// TargetProvider is the kind of CNI or load balancer resource to synchronize.
type TargetProvider string

const (
	TargetProviderCiliumLBIPPool    TargetProvider = "CiliumLoadBalancerIPPool"
	TargetProviderCiliumCIDRGroup   TargetProvider = "CiliumCIDRGroup"
	TargetProviderMetalLBIPPool     TargetProvider = "MetalLBIPAddressPool"
	TargetProviderGatewayAnnotation TargetProvider = "GatewayAnnotation"
)

// GatewayAnnotationConfig configures synchronizing derived IPv6 addresses into
// an annotation on a Gateway API Gateway without taking ownership of the
// Gateway itself.
type GatewayAnnotationConfig struct {
	// Key is the annotation key to manage on the target Gateway
	// (e.g. "external-dns-cloudflare.alpha.kubernetes.io/target").
	// +kubebuilder:validation:MinLength=1
	Key string `json:"key"`

	// StaticTargets are prepended before the derived IPv6 addresses.
	// +optional
	StaticTargets []string `json:"staticTargets,omitempty"`

	// HostOffset is ORed onto derived CIDR blocks to select a host address
	// (e.g. "::1"). When omitted, the network address of the CIDR is used.
	// Ignored for addressRange blocks.
	// +optional
	HostOffset string `json:"hostOffset,omitempty"`
}

// CiliumLBIPPoolConfig maps optional settings onto a CiliumLoadBalancerIPPool.
type CiliumLBIPPoolConfig struct {
	// +kubebuilder:validation:Enum=Yes;No
	// +optional
	AllowFirstLastIPs string `json:"allowFirstLastIPs,omitempty"`

	// +optional
	Disabled bool `json:"disabled,omitempty"`

	// +optional
	ServiceSelector *metav1.LabelSelector `json:"serviceSelector,omitempty"`
}

// MetalLBIPPoolConfig maps optional settings onto a MetalLB IPAddressPool.
type MetalLBIPPoolConfig struct {
	// +optional
	AutoAssign *bool `json:"autoAssign,omitempty"`

	// +optional
	AvoidBuggyIPs bool `json:"avoidBuggyIPs,omitempty"`
}

// TargetSpec identifies the resource that receives the derived blocks.
// +kubebuilder:validation:XValidation:rule="(self.provider == 'MetalLBIPAddressPool' || self.provider == 'GatewayAnnotation') ? (has(self.namespace) && size(self.namespace) > 0) : !has(self.namespace)",message="namespace is required only for MetalLBIPAddressPool and GatewayAnnotation"
type TargetSpec struct {
	// +kubebuilder:validation:Enum=CiliumLoadBalancerIPPool;CiliumCIDRGroup;MetalLBIPAddressPool;GatewayAnnotation
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="provider is immutable"
	Provider TargetProvider `json:"provider"`

	// Name is the target resource name. Defaults to DynamicIPPool metadata.name.
	// +optional
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="name is immutable"
	Name string `json:"name,omitempty"`

	// Namespace is the target namespace (required for MetalLBIPAddressPool and GatewayAnnotation).
	// +optional
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="namespace is immutable"
	Namespace string `json:"namespace,omitempty"`

	// +optional
	CiliumLoadBalancerIPPool *CiliumLBIPPoolConfig `json:"ciliumLoadBalancerIPPool,omitempty"`

	// +optional
	MetalLBIPAddressPool *MetalLBIPPoolConfig `json:"metalLBIPAddressPool,omitempty"`

	// +optional
	GatewayAnnotation *GatewayAnnotationConfig `json:"gatewayAnnotation,omitempty"`
}

// DynamicIPPoolSpec defines the desired state of DynamicIPPool.
type DynamicIPPoolSpec struct {
	PrefixRef  PrefixReference `json:"prefixRef"`
	Derivation DerivationSpec  `json:"derivation"`
	Target     TargetSpec      `json:"target"`
}

// DynamicIPPoolStatus defines the observed state of DynamicIPPool.
type DynamicIPPoolStatus struct {
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// ActiveBlocks lists the CIDR or start-stop blocks currently applied to the target.
	// +optional
	ActiveBlocks []string `json:"activeBlocks,omitempty"`

	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=dpool
// +kubebuilder:printcolumn:name="Provider",type=string,JSONPath=`.spec.target.provider`
// +kubebuilder:printcolumn:name="Blocks",type=string,JSONPath=`.status.activeBlocks`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// DynamicIPPool derives address blocks from a DynamicPrefix and synchronizes
// them into a CNI or load balancer IP pool resource.
type DynamicIPPool struct {
	metav1.TypeMeta `json:",inline"`

	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec DynamicIPPoolSpec `json:"spec"`

	// +optional
	Status DynamicIPPoolStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// DynamicIPPoolList contains a list of DynamicIPPool.
type DynamicIPPoolList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []DynamicIPPool `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &DynamicIPPool{}, &DynamicIPPoolList{})
		return nil
	})
}
