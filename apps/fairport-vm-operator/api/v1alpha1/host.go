package v1alpha1

import (
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type HostDevice struct {
	Address  string `json:"address"`
	Selector string `json:"selector"`
	Role     string `json:"role"`
	Driver   string `json:"driver,omitempty"`
	NUMA     int    `json:"numa"`
	Group    string `json:"iommuGroup,omitempty"`
	Isolated bool   `json:"isolated"`
	Resource string `json:"resource,omitempty"`
}

type Inventory struct {
	ObservedAt meta.Time    `json:"observedAt,omitempty"`
	Devices    []HostDevice `json:"devices,omitempty"`
	RDMA       []string     `json:"rdma,omitempty"`
}

type HostStatus struct {
	Inventory   `json:",inline"`
	NodeUID     string            `json:"nodeUID"`
	Ready       bool              `json:"ready"`
	Reason      string            `json:"reason"`
	Allocatable core.ResourceList `json:"allocatable,omitempty"`
	GPUs        int32             `json:"gpuCount"`
	Fabric      int32             `json:"fabricCount"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster,shortName=fpvmhost
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Ready",type=boolean,JSONPath=`.status.ready`
// +kubebuilder:printcolumn:name="GPUs",type=integer,JSONPath=`.status.gpuCount`
// +kubebuilder:printcolumn:name="Fabric",type=integer,JSONPath=`.status.fabricCount`
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=`.status.reason`
type FairportVMHost struct {
	meta.TypeMeta   `json:",inline"`
	meta.ObjectMeta `json:"metadata,omitempty"`
	Status          HostStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type FairportVMHostList struct {
	meta.TypeMeta `json:",inline"`
	meta.ListMeta `json:"metadata,omitempty"`
	Items         []FairportVMHost `json:"items"`
}
