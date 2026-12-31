package controller

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	core "k8s.io/api/core/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"
	kv "kubevirt.io/api/core/v1"
	"net"
	"net/netip"
	"reflect"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"strings"
)

// Keep the original allow policy intact when adding protection to an existing tenant.
func (a *run) policy(tenant api.TenantSpec) error {
	peer := map[string]any{"matchLabels": map[string]any{"compute.fairport.ai/guest": "true"}}
	spec := map[string]any{"endpointSelector": peer, "ingress": []any{map[string]any{"fromEndpoints": []any{peer}}}, "egress": []any{map[string]any{"toEndpoints": []any{peer}}}}
	entities := []any{"host", "remote-node", "kube-apiserver"}
	var deny []any
	if tenant.InternetAccess {
		excluded := []any{"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16", "198.18.0.0/15", "224.0.0.0/4", "240.0.0.0/4"}
		for _, block := range tenant.ExcludedCIDRs {
			prefix, err := netip.ParsePrefix(block)
			if err != nil || !prefix.Addr().Is4() || prefix.Masked() != prefix || prefix.Bits() == 0 {
				return fmt.Errorf("invalid excluded IPv4 prefix")
			}
			excluded = append(excluded, block)
		}
		spec["egress"] = append(spec["egress"].([]any), map[string]any{"toCIDRSet": []any{map[string]any{"cidr": "0.0.0.0/0", "except": excluded}}})
		deny = append(deny, map[string]any{"toCIDR": excluded})
	} else {
		entities = append(entities, "world")
	}
	// CIDRs cover external addresses. Cilium identifies managed pods by labels.
	notIn := func(key, value string) map[string]any {
		return map[string]any{"matchExpressions": []any{
			map[string]any{"key": key, "operator": "NotIn", "values": []any{value}},
		}}
	}
	deny = append(deny, map[string]any{"toEntities": entities},
		map[string]any{"toEndpoints": []any{
			notIn("k8s:io.kubernetes.pod.namespace", a.v.Namespace),
			notIn("compute.fairport.ai/guest", "true"),
		}})
	if err := a.ensurePolicy("fairport-frontend-deny", map[string]any{"endpointSelector": peer, "egressDeny": deny}); err != nil {
		return err
	}
	return a.ensurePolicy("fairport-frontend", spec)
}

func (a *run) ensurePolicy(name string, spec map[string]any) error {
	policy := &unstructured.Unstructured{}
	policy.SetAPIVersion("cilium.io/v2")
	policy.SetKind("CiliumNetworkPolicy")
	policy.SetName(name)
	policy.SetNamespace(a.v.Namespace)
	err := a.Get(a.ctx, client.ObjectKeyFromObject(policy), policy)
	if kerr.IsNotFound(err) {
		policy.Object["spec"] = spec
		if err = a.Create(a.ctx, policy); err != nil {
			return err
		}
		return pending
	}
	if err != nil {
		return err
	}
	if policy.GetDeletionTimestamp() != nil || !reflect.DeepEqual(policy.Object["spec"], spec) {
		return fmt.Errorf("unexpected tenant policy %s", name)
	}
	return nil
}
func (a *run) vm() *kv.VirtualMachine {
	return &kv.VirtualMachine{ObjectMeta: a.metadata(a.v.Namespace, a.v.Name)}
}
func (a *run) noInstance() error {
	err := a.Get(a.ctx, client.ObjectKeyFromObject(a.vm()), &kv.VirtualMachineInstance{})
	if kerr.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return pending
}

func (a *run) render(on bool) *kv.VirtualMachine {
	vm := a.vm()
	strategy := kv.RunStrategyHalted
	if on {
		strategy = kv.RunStrategyAlways
	}
	selector := a.p.DeepCopy().NodeSelector
	selector[hostLabel] = a.s.NodeName
	if a.diskGID != nil {
		selector[enrollment] = "true"
	}
	affinity := a.p.Affinity.DeepCopy()
	if affinity == nil {
		affinity = &core.Affinity{}
	}
	if affinity.PodAntiAffinity == nil {
		affinity.PodAntiAffinity = &core.PodAntiAffinity{}
	}
	anti := affinity.PodAntiAffinity
	anti.RequiredDuringSchedulingIgnoredDuringExecution = append(anti.RequiredDuringSchedulingIgnoredDuringExecution, core.PodAffinityTerm{TopologyKey: hostLabel, NamespaceSelector: &m.LabelSelector{}, LabelSelector: &m.LabelSelector{MatchLabels: map[string]string{"kubevirt.io": "virt-launcher"}}})
	disk := func(name string) kv.Disk {
		return kv.Disk{Name: name, DiskDevice: kv.DiskDevice{Disk: &kv.DiskTarget{Bus: kv.DiskBusVirtio}}}
	}
	sum := sha256.Sum256([]byte(a.s.DiskID))
	mac := net.HardwareAddr(append([]byte{2}, sum[:5]...)).String()
	res := a.p.Domain.Resources
	vm.Spec = kv.VirtualMachineSpec{RunStrategy: &strategy, Template: &kv.VirtualMachineInstanceTemplateSpec{
		ObjectMeta: m.ObjectMeta{Labels: map[string]string{"compute.fairport.ai/guest": "true", owner: string(a.v.UID)}, Annotations: map[string]string{"container.apparmor.security.beta.kubernetes.io/compute": "localhost/fp-virt"}},
		Spec: kv.VirtualMachineInstanceSpec{
			NodeSelector: selector, Tolerations: a.p.Tolerations, Affinity: affinity,
			Domain: kv.DomainSpec{
				CPU:       &kv.CPU{Model: "host-passthrough", DedicatedCPUPlacement: a.p.Dedicated, IsolateEmulatorThread: a.p.Dedicated},
				Resources: kv.ResourceRequirements{Requests: res.Requests, Limits: res.Limits},
				Devices: kv.Devices{AutoattachMemBalloon: ptr.To(false), AutoattachGraphicsDevice: ptr.To(false), Disks: []kv.Disk{disk("root"), disk("init")},
					Interfaces: []kv.Interface{{Name: "front", Model: "virtio", MacAddress: mac, InterfaceBindingMethod: kv.InterfaceBindingMethod{Masquerade: &kv.InterfaceMasquerade{}}}}},
			},
			Networks: []kv.Network{{Name: "front", NetworkSource: kv.NetworkSource{Pod: &kv.PodNetwork{}}}},
			Volumes: []kv.Volume{
				{Name: "root", VolumeSource: kv.VolumeSource{PersistentVolumeClaim: &kv.PersistentVolumeClaimVolumeSource{PersistentVolumeClaimVolumeSource: core.PersistentVolumeClaimVolumeSource{ClaimName: a.id()}}}},
				{Name: "init", VolumeSource: kv.VolumeSource{CloudInitNoCloud: &kv.CloudInitNoCloudSource{UserDataSecretRef: &core.LocalObjectReference{Name: a.p.Secret}}}},
			},
		}}}
	spec := &vm.Spec.Template.Spec
	if a.p.Rails != nil {
		a.p.Rails.attach(spec, mac)
	}
	if a.internet {
		spec.DNSPolicy = core.DNSNone
		spec.DNSConfig = &core.PodDNSConfig{Nameservers: []string{"1.1.1.1", "8.8.8.8"}}
	}
	if hw := a.p.Accelerators; hw != nil {
		devices := &spec.Domain.Devices
		if hw.Sockets > 0 {
			cpu := spec.Domain.CPU
			cpu.Sockets, cpu.MaxSockets, cpu.Threads = hw.Sockets, hw.Sockets, hw.Threads
			cpu.Cores = uint32(res.Requests.Cpu().Value() / int64(hw.Sockets*hw.Threads))
			// Without topoext AMD guests enumerate sibling threads as separate cores.
			if a.amd && cpu.Threads > 1 {
				cpu.Features = []kv.CPUFeature{{Name: "topoext", Policy: "force"}}
			}
		}
		if a.needsHook() {
			annotations := vm.Spec.Template.ObjectMeta.Annotations
			annotations["kubevirt.io/pci-topology-version"] = "v3"
			annotations["hooks.kubevirt.io/hookSidecars"] = fmt.Sprintf(`[{"args":["--version","v1alpha2"],"configMap":{"name":"%s","key":"domain.py","hookPath":"/usr/bin/onDefineDomain"}}]`, a.hook().Name)
		}
		for i := int64(0); i < a.p.GPUs; i++ {
			devices.GPUs = append(devices.GPUs, kv.GPU{Name: fmt.Sprintf("gpu%d", i), DeviceName: string(hw.GPUResource)})
		}
		for i := int32(0); i < hw.FabricCount; i++ {
			devices.HostDevices = append(devices.HostDevices, kv.HostDevice{Name: fmt.Sprintf("fabric%d", i), DeviceName: string(hw.FabricResource)})
		}
	}
	switch a.p.LaunchProvider {
	case "TDX":
		spec.Domain.LaunchSecurity = &kv.LaunchSecurity{TDX: &kv.TDX{}}
	case "SEV-SNP":
		spec.Domain.LaunchSecurity = &kv.LaunchSecurity{SNP: &kv.SEVSNP{}}
	}
	if a.p.Accelerators != nil || spec.Domain.LaunchSecurity != nil {
		spec.Domain.Firmware = &kv.Firmware{Bootloader: &kv.Bootloader{EFI: &kv.EFI{SecureBoot: ptr.To(false)}}}
	}
	return vm
}

//go:embed domain.py
var domainHook string

func (a *run) needsHook() bool {
	hw := a.p.Accelerators
	return hw != nil && (hw.PCIHole64GiB != 0 || hw.InterleaveNUMA)
}
func (a *run) hook() *core.ConfigMap {
	return &core.ConfigMap{ObjectMeta: a.metadata(a.v.Namespace, a.id()+"-domain")}
}
func (a *run) machine(on bool) error {
	vm := a.render(on)
	expected := vm.Spec.Template.Spec.Domain.LaunchSecurity
	target := *vm.Spec.RunStrategy
	want := vm.Spec.Template.Spec.DeepCopy()
	features := vm.Spec.Template.Spec.Domain.CPU.Features
	// Start only after the immutable domain hook is bound to this VM's UID.
	if a.needsHook() {
		vm.Spec.RunStrategy = ptr.To(kv.RunStrategyHalted)
	}
	if err := a.ensure(vm); err != nil {
		return err
	}
	t := vm.Spec.Template
	if t == nil || len(t.Spec.Volumes) != 2 || t.Spec.Volumes[0].PersistentVolumeClaim == nil || t.Spec.Volumes[0].PersistentVolumeClaim.ClaimName != a.id() || t.Spec.NodeSelector[hostLabel] != a.s.NodeName {
		return fmt.Errorf("unexpected guest disk or placement")
	}
	if on && a.p.Rails != nil && !matchingRails(&t.Spec, want) {
		return fmt.Errorf("guest rail configuration changed")
	}
	if on && !reflect.DeepEqual(t.Spec.Domain.LaunchSecurity, expected) {
		return fmt.Errorf("unexpected guest launch security")
	}
	if on && a.needsHook() {
		hw := a.p.Accelerators
		script := strings.NewReplacer("__GIB__", fmt.Sprint(hw.PCIHole64GiB), "__INTERLEAVE__", fmt.Sprint(hw.InterleaveNUMA)).Replace(domainHook)
		cm := a.hook()
		cm.Immutable = ptr.To(true)
		cm.OwnerReferences = []m.OwnerReference{{APIVersion: "kubevirt.io/v1", Kind: "VirtualMachine", Name: vm.Name, UID: vm.UID}}
		cm.Data = map[string]string{"domain.py": script}
		if err := a.ensure(cm); err != nil {
			return err
		}
		if !ptr.Deref(cm.Immutable, false) || cm.Data["domain.py"] != script || len(cm.OwnerReferences) != 1 || cm.OwnerReferences[0].UID != vm.UID {
			return fmt.Errorf("unexpected domain hook")
		}
	}
	if ptr.Deref(vm.Spec.RunStrategy, "") != target {
		if on && len(features) > 0 && t.Spec.Domain.CPU != nil && len(t.Spec.Domain.CPU.Features) == 0 {
			t.Spec.Domain.CPU.Features = features
		}
		vm.Spec.RunStrategy = &target
		if err := a.Update(a.ctx, vm); err != nil {
			return err
		}
		return pending
	}
	if !on {
		return a.noInstance()
	}
	if !vm.Status.Ready {
		return pending
	}
	if expected != nil {
		instance := &kv.VirtualMachineInstance{}
		if err := a.Get(a.ctx, client.ObjectKeyFromObject(vm), instance); err != nil {
			return err
		}
		if !m.IsControlledBy(instance, vm) || instance.Status.NodeName != a.s.NodeName || !reflect.DeepEqual(instance.Spec.Domain.LaunchSecurity, expected) {
			return fmt.Errorf("unexpected instance launch security or placement")
		}
	}
	return nil
}
