package controller

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
	"net/url"
	"slices"
	"strings"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

const gib = 1 << 30
const hostLabel = "kubernetes.io/hostname"
const owner = "compute.fairport.ai/owner"
const finalizer = "compute.fairport.ai/storage"
const pool = "fp-vm-lvm"

type plan struct {
	Rails          *rails `json:",omitempty"`
	LaunchProvider string `json:",omitempty"`
	Dedicated      bool
	api.TemplateSpec
	Image, Checksum, Secret string
	Accelerators            *api.Accelerators
	GPUs                    int64
}

func equal(r api.Resources) (core.ResourceList, error) {
	m := core.ResourceList{}
	for _, list := range []core.ResourceList{r.Requests, r.Limits} {
		for k, q := range list {
			if k != "cpu" && k != "memory" && k != "gpu" {
				return nil, fmt.Errorf("unsupported resource %s", k)
			}
			if old, ok := m[k]; ok && !q.Equal(old) {
				return nil, fmt.Errorf("overcommit is disabled for %s", k)
			}
			if _, ok := q.AsInt64(); !ok || q.Sign() < 0 {
				return nil, fmt.Errorf("expected whole %s", k)
			}
			m[k] = q
		}
	}
	return m, nil
}

func resolve(v *api.FairportVM, p *api.VMProfile, t *api.VMTenant) (plan, int64, error) {
	s := v.Spec
	b := p.Spec.Template.Spec
	x := plan{Dedicated: p.Spec.DedicatedCPUPlacement == nil || *p.Spec.DedicatedCPUPlacement, TemplateSpec: *b.DeepCopy(), Image: p.Spec.ImageURL, Checksum: p.Spec.SHA256, Secret: s.CloudInit.UserDataSecretRef.Name}
	if cc := s.ConfidentialComputing; cc != nil && cc.Enabled {
		switch cc.Provider {
		case "", "Auto":
			x.LaunchProvider = "Auto"
		case "SEV-SNP", "TDX":
			x.LaunchProvider = cc.Provider
		default:
			return x, 0, fmt.Errorf("unknown confidential computing provider")
		}
	}
	if t.Name != v.Namespace || !slices.Contains(t.Spec.AllowedProfiles, s.Profile) || p.Name != s.Profile {
		return x, 0, fmt.Errorf("tenant does not allow profile")
	}
	u, err := url.Parse(x.Image)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(x.Checksum) != 64 || len(validation.IsDNS1123Subdomain(x.Secret)) != 0 {
		return x, 0, fmt.Errorf("invalid image or bootstrap reference")
	}
	if s.RunStrategy != "Always" && s.RunStrategy != "Halted" {
		return x, 0, fmt.Errorf("invalid run strategy")
	}
	m, err := equal(b.Domain.Resources)
	if err != nil {
		return x, 0, err
	}
	gpu := m["gpu"]
	override, err := equal(s.Domain.Resources)
	if err != nil {
		return x, 0, err
	}
	for k, q := range override {
		if q.Cmp(m[k]) > 0 {
			return x, 0, fmt.Errorf("%s exceeds profile maximum", k)
		}
		m[k] = q
	}
	if m.Cpu().Sign() <= 0 || m.Memory().Sign() <= 0 {
		return x, 0, fmt.Errorf("positive CPU and memory required")
	}
	if !gpu.Equal(m["gpu"]) {
		return x, 0, fmt.Errorf("all profile GPUs must be assigned")
	}
	x.GPUs = gpu.Value()
	x.Accelerators = p.Spec.Accelerators
	if x.GPUs > 64 || (x.GPUs == 0) != (x.Accelerators == nil) {
		return x, 0, fmt.Errorf("profile GPU count and device mapping must agree")
	}
	if hw := x.Accelerators; hw != nil {
		if hw.Sockets != 0 || hw.Threads != 0 {
			if hw.Sockets == 0 || hw.Sockets > 256 || hw.Threads == 0 || hw.Threads > 2 || m.Cpu().Value()%int64(hw.Sockets*hw.Threads) != 0 {
				return x, 0, fmt.Errorf("CPU count must fit the profile sockets and threads")
			}
		}
		if size := hw.PCIHole64GiB; size > 65536 || size&(size-1) != 0 {
			return x, 0, fmt.Errorf("PCI aperture must be a power of two in GiB")
		}
		if hw.InterleaveNUMA && x.Dedicated {
			return x, 0, fmt.Errorf("NUMA interleaving requires shared CPU placement")
		}
		valid := func(key core.ResourceName) bool {
			return strings.Contains(string(key), "/") && len(validation.IsQualifiedName(string(key))) == 0
		}
		if !valid(hw.GPUResource) || hw.FabricCount < 0 || hw.FabricCount > 64 || hw.FabricCount > 0 && (!valid(hw.FabricResource) || hw.FabricResource == hw.GPUResource) {
			return x, 0, fmt.Errorf("invalid accelerator resource")
		}
	}
	delete(m, "gpu")
	x.Domain.Resources = api.Resources{Requests: m, Limits: m.DeepCopy()}
	if b.NodeSelector[qualifiedLabel] == "" {
		return x, 0, fmt.Errorf("profile requires fairport.ai/vm-qualified")
	}
	for k, value := range s.NodeSelector {
		if old, ok := b.NodeSelector[k]; ok && old != value {
			return x, 0, fmt.Errorf("conflicting selector %s", k)
		}
		x.NodeSelector[k] = value
	}
	if s.Affinity != nil {
		x.Affinity = s.Affinity.DeepCopy()
	}
	if s.Tolerations != nil {
		x.Tolerations = s.Tolerations
	}
	size := s.Storage.RootDisk.Size
	if size == "" {
		size = b.Storage.RootDisk.Size
	}
	n, err := diskSize(size)
	x.Storage = api.Storage{}
	return x, n, err
}

func diskSize(size string) (int64, error) {
	if size == "" {
		size = "128Gi"
	}
	q, err := resource.ParseQuantity(size)
	n, exact := q.AsInt64()
	if err != nil || !exact || n%gib != 0 || n < 8*gib || n > 65536*gib {
		return 0, fmt.Errorf("expected 8–65536 whole GiB")
	}
	return n / gib, nil
}

func (p plan) hash(profile string) string {
	data, _ := json.Marshal(p)
	return fmt.Sprintf("%x", sha256.Sum256(append(data, []byte(profile)...)))
}

func matches(n *core.Node, p plan) bool {
	if n.Spec.Unschedulable || n.DeletionTimestamp != nil || n.Labels[hostLabel] != n.Name {
		return false
	}
	for k, v := range p.NodeSelector {
		if s, ok := n.Labels[k]; !ok || s != v {
			return false
		}
	}
	if p.Affinity != nil && p.Affinity.NodeAffinity != nil && p.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution != nil {
		selector, err := nodeaffinity.NewNodeSelector(p.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution)
		if err != nil || !selector.Match(n) {
			return false
		}
	}
	if hw := p.Accelerators; hw != nil {
		gpu, fabric := n.Status.Allocatable[hw.GPUResource], n.Status.Allocatable[hw.FabricResource]
		if gpu.Value() != p.GPUs || fabric.Value() != int64(hw.FabricCount) {
			return false
		}
	}
	for _, taint := range n.Spec.Taints {
		if taint.Effect != core.TaintEffectPreferNoSchedule && !slices.ContainsFunc(p.Tolerations, func(t core.Toleration) bool { return t.ToleratesTaint(&taint) }) {
			return false
		}
	}
	for k, q := range p.Domain.Resources.Requests {
		a := n.Status.Allocatable[k]
		if a.Cmp(q) < 0 {
			return false
		}
	}
	for _, c := range n.Status.Conditions {
		if c.Type == core.NodeReady {
			return c.Status == core.ConditionTrue
		}
	}
	return false
}
