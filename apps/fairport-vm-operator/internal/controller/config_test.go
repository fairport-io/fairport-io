package controller

import (
	"context"
	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/runtime"
	kv "kubevirt.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"strings"
	"testing"
)

func TestDefaults(t *testing.T) {
	p := &api.VMProfile{}
	p.Name = "test"
	p.Spec.ImageURL = "https://example.org/image"
	p.Spec.SHA256 = strings.Repeat("a", 64)
	b := &p.Spec.Template.Spec
	b.NodeSelector = map[string]string{"fairport.ai/vm-qualified": "cpu"}
	b.Domain.Resources.Requests = core.ResourceList{"cpu": resource.MustParse("4"), "memory": resource.MustParse("8Gi")}
	tenant := &api.VMTenant{}
	tenant.Name = "customer"
	tenant.Spec.AllowedProfiles = []string{"test"}
	v := &api.FairportVM{}
	v.Namespace = tenant.Name
	v.Spec.Profile = p.Name
	v.Spec.CloudInit.UserDataSecretRef.Name = "data"
	v.Spec.RunStrategy = "Always"
	v.Spec.Domain.Resources.Requests = core.ResourceList{"cpu": resource.MustParse("2")}
	x, size, err := resolve(v, p, tenant)
	if err != nil || size != 128 || x.Domain.Resources.Limits.Cpu().Value() != 2 || x.Domain.Resources.Requests.Memory().Value() != 8*gib {
		t.Fatal(err, x)
	}
	for _, change := range []func(*api.FairportVMSpec){
		func(s *api.FairportVMSpec) { s.Profile = "foreign" },
		func(s *api.FairportVMSpec) { s.Storage.RootDisk.Size = "1Gi" },
		func(s *api.FairportVMSpec) { s.NodeSelector = map[string]string{"fairport.ai/vm-qualified": "other"} },
		func(s *api.FairportVMSpec) {
			s.Domain.Resources.Limits = core.ResourceList{"cpu": resource.MustParse("4")}
		},
		func(s *api.FairportVMSpec) { s.Domain.Resources.Requests["gpu"] = resource.MustParse("1") },
		func(s *api.FairportVMSpec) { s.Domain.Resources.Requests["cpu"] = resource.MustParse("500m") },
		func(s *api.FairportVMSpec) { s.Domain.Resources.Requests["memory"] = resource.MustParse("9Gi") },
	} {
		bad := v.DeepCopy()
		change(&bad.Spec)
		if _, _, err := resolve(bad, p, tenant); err == nil {
			t.Fatalf("accepted %+v", bad.Spec)
		}
	}
	a := run{v: v, s: &v.Status, p: x, Reconciler: &Reconciler{Image: "helper"}}
	a.s.NodeName = "worker"
	a.s.DiskID = "disk"
	guest := a.render(true).Spec.Template.Spec
	if guest.NodeSelector[hostLabel] != "worker" || len(guest.Affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution) != 1 || guest.Volumes[0].PersistentVolumeClaim.ClaimName != "fp-disk" {
		t.Fatal(guest)
	}
	for _, action := range []string{"format", "open", "import", "resize", "close", "wipe", "erase"} {
		pod := a.pod(action).Spec
		key := false
		for _, volume := range pod.Volumes {
			if volume.Secret != nil {
				key = true
			}
		}
		if key != (action == "format" || action == "open" || action == "erase") || *pod.AutomountServiceAccountToken {
			t.Fatal(action)
		}
		if action == "import" {
			script := pod.Containers[0].Command[2]
			if strings.Contains(script, "/dev/zero") || !strings.Contains(script, "-S 0 ubuntu.img /dev/target") {
				t.Fatal("import must write image holes without zeroing the entire disk")
			}
		}
		if action == "import" || action == "resize" {
			if !*pod.Containers[0].SecurityContext.RunAsNonRoot {
				t.Fatal(action)
			}
		} else if *pod.Containers[0].SecurityContext.RunAsUser != 0 {
			t.Fatal(action)
		}
	}
}

func TestWholeNode(t *testing.T) {
	profile := &api.VMProfile{}
	profile.Name = "accelerated"
	profile.Spec.ImageURL = "https://example.org/image"
	profile.Spec.SHA256 = strings.Repeat("a", 64)
	profile.Spec.Accelerators = &api.Accelerators{GPUResource: "example.org/gpu", FabricResource: "example.org/fabric", FabricCount: 4}
	profile.Spec.Template.Spec.NodeSelector = map[string]string{"fairport.ai/vm-qualified": "tested"}
	profile.Spec.Template.Spec.Domain.Resources.Requests = core.ResourceList{"cpu": resource.MustParse("240"), "memory": resource.MustParse("1920Gi"), "gpu": resource.MustParse("8")}
	tenant := &api.VMTenant{}
	tenant.Name = "test"
	tenant.Spec.AllowedProfiles = []string{profile.Name}
	v := &api.FairportVM{}
	v.Namespace = tenant.Name
	v.Spec.Profile = profile.Name
	v.Spec.RunStrategy = "Always"
	v.Spec.CloudInit.UserDataSecretRef.Name = "init"
	p, _, err := resolve(v, profile, tenant)
	if err != nil {
		t.Fatal(err)
	}
	a := run{v: v, s: &v.Status, p: p}
	d := a.render(true).Spec.Template.Spec.Domain
	if len(d.Devices.GPUs) != 8 || len(d.Devices.HostDevices) != 4 {
		t.Fatal(d.Devices)
	}
	if _, exists := d.Resources.Requests["gpu"]; exists {
		t.Fatal("synthetic resource in native VM")
	}
	shared := false
	profile.Spec.DedicatedCPUPlacement = &shared
	hw := profile.Spec.Accelerators
	hw.Sockets, hw.Threads, hw.PCIHole64GiB, hw.InterleaveNUMA = 2, 2, 16384, true
	a.p, _, err = resolve(v, profile, tenant)
	if err != nil {
		t.Fatal(err)
	}
	vm := a.render(true).Spec.Template
	cpu := vm.Spec.Domain.CPU
	if cpu.DedicatedCPUPlacement || cpu.Cores != 60 || cpu.Sockets != 2 || cpu.Threads != 2 || !strings.Contains(vm.ObjectMeta.Annotations["hooks.kubevirt.io/hookSidecars"], a.hook().Name) {
		t.Fatal(vm)
	}
	scheme := runtime.NewScheme()
	if err := kv.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := core.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	v.Name, v.UID, a.s.DiskID = "guest", "pilot", "test"
	stopped := a.render(false)
	stopped.UID = "original"
	if len(stopped.Spec.Template.Spec.Domain.CPU.Features) != 0 {
		t.Fatal("unexpected AMD feature")
	}
	a.amd = true
	if features := a.render(true).Spec.Template.Spec.Domain.CPU.Features; len(features) != 1 || features[0].Name != "topoext" {
		t.Fatal(features)
	}
	a.Reconciler = &Reconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(stopped).Build()}
	a.ctx = context.Background()
	if err := a.machine(true); err != pending {
		t.Fatal("missing hook did not delay start", err)
	}
	cm := a.hook()
	if err := a.read(cm); err != nil {
		t.Fatal(err)
	}
	if !*cm.Immutable || cm.OwnerReferences[0].UID != stopped.UID || !strings.Contains(cm.Data["domain.py"], "size = 16384") {
		t.Fatal("unexpected hook")
	}
	if err := a.machine(true); err != pending {
		t.Fatal(err)
	}
	if err := a.read(stopped); err != nil || *stopped.Spec.RunStrategy != kv.RunStrategyAlways {
		t.Fatal("guest did not start", err)
	}
	if features := stopped.Spec.Template.Spec.Domain.CPU.Features; len(features) != 1 || features[0].Name != "topoext" {
		t.Fatal(features)
	}
	hw.PCIHole64GiB = 8192
	if err := a.machine(true); err == nil || err == pending {
		t.Fatal("accepted stale script")
	}
	if err := a.machine(false); err != pending {
		t.Fatal("cannot stop with stale script", err)
	}
	hw.PCIHole64GiB = 16384
	v.Spec.Domain.Resources.Requests = core.ResourceList{"cpu": resource.MustParse("239")}
	if _, _, err = resolve(v, profile, tenant); err == nil {
		t.Fatal("invalid topology accepted")
	}
	v.Spec.Domain.Resources.Requests = core.ResourceList{"gpu": resource.MustParse("1")}
	if _, _, err = resolve(v, profile, tenant); err == nil {
		t.Fatal("partial allocation accepted")
	}
}

func TestConfidentialLaunch(t *testing.T) {
	v := &api.FairportVM{}
	v.Name, v.Namespace, v.UID = "guest", "test", "id"
	n := &core.Node{}
	n.Name = "worker"
	n.Labels = map[string]string{hostLabel: n.Name}
	n.Status.Conditions = []core.NodeCondition{{Type: core.NodeReady, Status: core.ConditionTrue}}
	a := run{v: v, s: &v.Status, Reconciler: &Reconciler{}, p: plan{TemplateSpec: api.TemplateSpec{NodeSelector: map[string]string{}}}}
	a.s.NodeName = n.Name
	if a.render(true).Spec.Template.Spec.Domain.LaunchSecurity != nil {
		t.Fatal("default changed")
	}
	plain := a.p.hash("test")
	a.p.LaunchProvider = "Auto"
	if ok, _ := a.eligible(n); ok {
		t.Fatal("missing hardware")
	}
	for label, provider := range map[string]string{kv.TDXLabel: "TDX", kv.SEVSNPLabel: "SEV-SNP"} {
		n.Labels[label] = "true"
		a.p.LaunchProvider = "Auto"
		if ok, err := a.eligible(n); !ok || err != nil {
			t.Fatal(provider, err)
		}
		a.p.LaunchProvider = launchProvider(n)
		if a.p.LaunchProvider != provider || a.p.hash("test") == plain {
			t.Fatal("provider not pinned")
		}
		vm := a.render(true)
		d := vm.Spec.Template.Spec.Domain
		if d.Firmware.Bootloader.EFI == nil || (d.LaunchSecurity.TDX != nil) != (provider == "TDX") || (d.LaunchSecurity.SNP != nil) != (provider == "SEV-SNP") {
			t.Fatal(d.LaunchSecurity)
		}
		vm.Spec.Template.Spec.Domain.LaunchSecurity = nil
		vm.Status.Ready = true
		scheme := runtime.NewScheme()
		if err := kv.AddToScheme(scheme); err != nil {
			t.Fatal(err)
		}
		a.Client = fake.NewClientBuilder().WithScheme(scheme).WithObjects(vm).Build()
		a.ctx = context.Background()
		if err := a.machine(true); err == nil || !strings.Contains(err.Error(), "launch security") {
			t.Fatal(err)
		}
		delete(n.Labels, label)
	}
	n.Labels[kv.TDXLabel] = "true"
	a.p.LaunchProvider = "SEV-SNP"
	if ok, _ := a.eligible(n); ok {
		t.Fatal("wrong hardware")
	}
	n.Labels[kv.SEVSNPLabel] = "true"
	a.p.LaunchProvider = "Auto"
	if ok, _ := a.eligible(n); ok {
		t.Fatal("ambiguous hardware")
	}
}
