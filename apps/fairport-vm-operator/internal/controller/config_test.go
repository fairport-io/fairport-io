package controller

import (
	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"strings"
	"testing"
)

func TestDefaults(t *testing.T) {
	p := &api.VMProfile{}
	p.Name = "test"
	p.Spec.ImageURL = "https://example.org/image"
	p.Spec.SHA256 = strings.Repeat("a", 64)
	b := &p.Spec.Template.Spec
	b.NodeSelector = map[string]string{"fp.ai/vm-qualified": "cpu"}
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
		func(s *api.FairportVMSpec) { s.NodeSelector = map[string]string{"fp.ai/vm-qualified": "other"} },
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
	for _, action := range []string{"format", "open", "import", "resize", "close", "wipe"} {
		pod := a.pod(action).Spec
		key := false
		for _, volume := range pod.Volumes {
			if volume.Secret != nil {
				key = true
			}
		}
		if key != (action == "format" || action == "open") || *pod.AutomountServiceAccountToken {
			t.Fatal(action)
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
	profile.Spec.Template.Spec.NodeSelector = map[string]string{"fp.ai/vm-qualified": "tested"}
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
	v.Spec.Domain.Resources.Requests = core.ResourceList{"gpu": resource.MustParse("1")}
	if _, _, err = resolve(v, profile, tenant); err == nil {
		t.Fatal("partial allocation accepted")
	}
	if a.policy(api.TenantSpec{InternetAccess: true}) == nil {
		t.Fatal("no site exclusions")
	}
}
