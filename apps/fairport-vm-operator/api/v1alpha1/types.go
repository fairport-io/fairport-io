// +kubebuilder:object:generate=true
// +groupName=compute.fairport.ai
package v1alpha1

import (
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var GroupVersion = schema.GroupVersion{Group: "compute.fairport.ai", Version: "v1alpha1"}

func AddToScheme(s *runtime.Scheme) {
	s.AddKnownTypes(GroupVersion, &FairportVM{}, &FairportVMList{}, &VMProfile{}, &VMProfileList{}, &VMTenant{}, &VMTenantList{}, &TenantNetwork{}, &TenantNetworkList{}, &FairportVMHost{}, &FairportVMHostList{})
	meta.AddToGroupVersion(s, GroupVersion)
}

type Domain struct {
	Resources Resources `json:"resources,omitempty"`
}
type Resources struct {
	Requests core.ResourceList `json:"requests,omitempty"`
	Limits   core.ResourceList `json:"limits,omitempty"`
}
type RootDisk struct {
	Size string `json:"size,omitempty"`
}
type Storage struct {
	RootDisk RootDisk `json:"rootDisk,omitempty"`
}
type TemplateSpec struct {
	Domain       Domain            `json:"domain,omitempty"`
	Storage      Storage           `json:"storage,omitempty"`
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	Tolerations  []core.Toleration `json:"tolerations,omitempty"`
	Affinity     *core.Affinity    `json:"affinity,omitempty"`
}
type CloudInit struct {
	UserDataSecretRef core.LocalObjectReference `json:"userDataSecretRef"`
}
type SSHAccess struct {
	Enabled bool `json:"enabled,omitempty"`
}
type Access struct {
	SSH SSHAccess `json:"ssh,omitempty"`
}
type ConfidentialComputing struct {
	Enabled bool `json:"enabled"`
	// +kubebuilder:default=Auto
	// +kubebuilder:validation:Enum=Auto;TDX;SEV-SNP
	Provider string `json:"provider,omitempty"`
}
type FairportVMSpec struct {
	ConfidentialComputing *ConfidentialComputing `json:"confidentialComputing,omitempty"`
	Access                Access                 `json:"access,omitempty"`
	TemplateSpec          `json:",inline"`
	// +kubebuilder:validation:MinLength=1
	Profile   string    `json:"profile"`
	CloudInit CloudInit `json:"cloudInit"`
	// +kubebuilder:default=Always
	// +kubebuilder:validation:Enum=Always;Halted
	RunStrategy string `json:"runStrategy,omitempty"`
	// +kubebuilder:default=0
	// +kubebuilder:validation:Minimum=0
	ReimageGeneration int64 `json:"reimageGeneration,omitempty"`
}
type FairportVMStatus struct {
	SSHHost               string            `json:"sshHost,omitempty"`
	HelperTolerations     []core.Toleration `json:"helperTolerations,omitempty"`
	Phase                 string            `json:"phase,omitempty"`
	ObservedGeneration    int64             `json:"observedGeneration,omitempty"`
	NodeName              string            `json:"nodeName,omitempty"`
	NodeUID               string            `json:"nodeUID,omitempty"`
	BackingPV             string            `json:"backingPV,omitempty"`
	KeyUID                string            `json:"keyUID,omitempty"`
	DiskID                string            `json:"diskID,omitempty"`
	DiskStage             string            `json:"diskStage,omitempty"`
	CapacityGiB           int64             `json:"capacityGiB,omitempty"`
	TargetGiB             int64             `json:"targetGiB,omitempty"`
	LastReimageGeneration int64             `json:"lastReimageGeneration,omitempty"`
	ConfigurationHash     string            `json:"configurationHash,omitempty"`
	Conditions            []meta.Condition  `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:shortName=fpvm
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Node",type=string,JSONPath=".status.nodeName"
// +kubebuilder:printcolumn:name="Profile",type=string,JSONPath=".spec.profile"
// +kubebuilder:printcolumn:name="DiskGiB",type=integer,JSONPath=".status.capacityGiB"
type FairportVM struct {
	meta.TypeMeta   `json:",inline"`
	meta.ObjectMeta `json:"metadata,omitempty"`
	Spec            FairportVMSpec   `json:"spec"`
	Status          FairportVMStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type FairportVMList struct {
	meta.TypeMeta `json:",inline"`
	meta.ListMeta `json:"metadata,omitempty"`
	Items         []FairportVM `json:"items"`
}
type Template struct {
	Spec TemplateSpec `json:"spec"`
}

// Accelerators are configured only by the administrator of a qualified profile.
type Accelerators struct {
	// Optional guest topology. Cores per socket are derived from the CPU request.
	// +kubebuilder:validation:Maximum=256
	Sockets uint32 `json:"sockets,omitempty"`
	// +kubebuilder:validation:Maximum=2
	Threads uint32 `json:"threads,omitempty"`
	// Optional power-of-two 64-bit PCI aperture for large BAR devices.
	// +kubebuilder:validation:Maximum=65536
	PCIHole64GiB   uint32            `json:"pciHole64GiB,omitempty"`
	InterleaveNUMA bool              `json:"interleaveNUMA,omitempty"`
	GPUResource    core.ResourceName `json:"gpuResource"`
	FabricResource core.ResourceName `json:"fabricResource,omitempty"`
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=64
	FabricCount int32 `json:"fabricCount,omitempty"`
}
type ProfileSpec struct {
	// +kubebuilder:default=true
	DedicatedCPUPlacement *bool         `json:"dedicatedCPUPlacement,omitempty"`
	Accelerators          *Accelerators `json:"accelerators,omitempty"`
	Template              Template      `json:"template"`
	// Pinned, operator-approved cloud image.
	ImageURL string `json:"imageURL"`
	// +kubebuilder:validation:Pattern="^[a-f0-9]{64}$"
	SHA256 string `json:"sha256"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster
type VMProfile struct {
	meta.TypeMeta   `json:",inline"`
	meta.ObjectMeta `json:"metadata,omitempty"`
	Spec            ProfileSpec `json:"spec"`
}

// +kubebuilder:object:root=true
type VMProfileList struct {
	meta.TypeMeta `json:",inline"`
	meta.ListMeta `json:"metadata,omitempty"`
	Items         []VMProfile `json:"items"`
}
type TenantSpec struct {
	// Attach an operator-allocated dual-plane RoCE network to every guest.
	RDMA bool `json:"rdma,omitempty"`
	// Include all site-owned public and management routes before enabling internet.
	InternetAccess bool     `json:"internetAccess,omitempty"`
	ExcludedCIDRs  []string `json:"excludedCIDRs,omitempty"`
	// +kubebuilder:validation:MinItems=1
	AllowedProfiles []string `json:"allowedProfiles"`
}

type TenantStatus struct {
	Network      string           `json:"network,omitempty"`
	NetworkUID   string           `json:"networkUID,omitempty"`
	Hosts        map[string]int32 `json:"hosts,omitempty"`
	NamespaceUID string           `json:"namespaceUID,omitempty"`
	Conditions   []meta.Condition `json:"conditions,omitempty"`
}

// VMTenant is keyed by namespace so a namespace cannot claim two tenants.
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
type VMTenant struct {
	meta.TypeMeta   `json:",inline"`
	meta.ObjectMeta `json:"metadata,omitempty"`
	Spec            TenantSpec   `json:"spec"`
	Status          TenantStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type VMTenantList struct {
	meta.TypeMeta `json:",inline"`
	meta.ListMeta `json:"metadata,omitempty"`
	Items         []VMTenant `json:"items"`
}

// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="Network ownership and VLAN block are immutable"
type TenantNetworkSpec struct {
	Tenant    string `json:"tenant"`
	TenantUID string `json:"tenantUID"`
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=4077
	// +kubebuilder:validation:XValidation:rule="self % 20 == 1",message="Expected first tag of a dual-plane block"
	FirstVLAN int32 `json:"firstVLAN"`
}

// TenantNetwork reserves 16 distinct VLANs on eight dual-port adapters.
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Tenant",type=string,JSONPath=".spec.tenant"
// +kubebuilder:printcolumn:name="FirstVLAN",type=integer,JSONPath=".spec.firstVLAN"
type TenantNetwork struct {
	meta.TypeMeta   `json:",inline"`
	meta.ObjectMeta `json:"metadata,omitempty"`
	Spec            TenantNetworkSpec `json:"spec"`
}

// +kubebuilder:object:root=true
type TenantNetworkList struct {
	meta.TypeMeta `json:",inline"`
	meta.ListMeta `json:"metadata,omitempty"`
	Items         []TenantNetwork `json:"items"`
}
