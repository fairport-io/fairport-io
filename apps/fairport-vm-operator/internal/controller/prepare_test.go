package controller

import (
	"context"
	"testing"
	"time"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	"github.com/fairport-io/fairport-io/apps/fairport-vm-operator/internal/discovery"
	apps "k8s.io/api/apps/v1"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	kv "kubevirt.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"strings"
)

func TestWorkerPreparation(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	api.AddToScheme(scheme)
	for _, add := range []func(*runtime.Scheme) error{core.AddToScheme, apps.AddToScheme, batch.AddToScheme, kv.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	n := &core.Node{ObjectMeta: m.ObjectMeta{Name: "worker", UID: "first", Labels: map[string]string{hostLabel: "worker", "kubernetes.io/os": "linux", enrollment: "true", "keep": "yes"}}}
	n.Status.NodeInfo.BootID = "boot"
	n.Status.Allocatable = core.ResourceList{"cpu": resource.MustParse("8"), "memory": resource.MustParse("64Gi")}
	lvm := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "local.openebs.io/v1alpha1", "kind": "LVMNode", "metadata": map[string]any{"name": n.Name, "namespace": "openebs"}, "volumeGroups": []any{map[string]any{"name": "fp_vm", "free": "150Gi", "size": "200Gi"}}}}
	n.Status.Conditions = []core.NodeCondition{{Type: core.NodeReady, Status: core.ConditionTrue}}
	p := &api.VMProfile{ObjectMeta: m.ObjectMeta{Name: "gpu", UID: "profile"}}
	p.Spec.Template.Spec.NodeSelector = map[string]string{qualifiedLabel: "pool"}
	p.Spec.Template.Spec.Domain.Resources.Requests = core.ResourceList{"cpu": resource.MustParse("4"), "memory": resource.MustParse("16Gi"), "gpu": resource.MustParse("1")}
	p.Spec.DedicatedCPUPlacement = ptr.To(false)
	p.Spec.Accelerators = &api.Accelerators{GPUResource: "example.org/gpu", FabricResource: "example.org/fabric", FabricCount: 1}
	other := kv.PciHostDevice{PCIVendorSelector: "DEAD:0001", ResourceName: "example.org/other", ExternalResourceProvider: true}
	k := &kv.KubeVirt{ObjectMeta: m.ObjectMeta{Name: "kv", Namespace: "kubevirt"}}
	k.Spec.Configuration.PermittedHostDevices = &kv.PermittedHostDevices{PciHostDevices: []kv.PciHostDevice{other}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(n, p, k, lvm).WithIndex(&core.Pod{}, "spec.nodeName", func(o client.Object) []string { return []string{o.(*core.Pod).Spec.NodeName} }).Build()
	r := HostReconciler{Client: c, Namespace: "ops", Image: "example", AppArmor: "profile"}
	inv := api.Inventory{ObservedAt: m.Now(), Devices: []api.HostDevice{
		{Address: "0000:01:00.0", Role: "gpu", Selector: "CAFE:0001", Group: "1", Isolated: true, Driver: "nvidia"},
		{Address: "0000:02:00.0", Role: "fabric", Selector: "CAFE:0002", Group: "2", Isolated: true},
		{Address: "0000:03:00.0", Role: "network", Selector: "CAFE:0003", Driver: "mlx5_core"},
	}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func(reason string) {
		t.Helper()
		got, err := r.prepare(ctx, n, &api.HostStatus{Inventory: inv}, k)
		if got != reason || err != nil && reason != "DrainRequired" && reason != "ReservationConflict" {
			t.Fatalf("got %s (%v), want %s", got, err, reason)
		}
	}
	n.Labels[enrollment] = "false"
	check("NotEnrolled")
	n.Labels[enrollment] = "true"
	n.Labels["fairport.io/vm"] = "true"
	check("LegacyBinderConflict")
	delete(n.Labels, "fairport.io/vm")
	check("DrainRequired")
	n.Spec.Unschedulable = true
	must(c.Update(ctx, n))
	lock := &core.ConfigMap{ObjectMeta: m.ObjectMeta{Name: "vm-worker", Namespace: "kubevirt"}}
	must(c.Create(ctx, lock))
	check("ReservationConflict")
	must(c.Delete(ctx, lock))
	pod := &core.Pod{ObjectMeta: m.ObjectMeta{Name: "busy", Namespace: "tenant"}, Spec: core.PodSpec{NodeName: n.Name}}
	must(c.Create(ctx, pod))
	check("DrainRequired")
	must(c.Delete(ctx, pod))
	const release = "abcdef-1234-ABCD-efgh-4567-ijkl-mn8901"
	lvm.Object["volumeGroups"] = []any{map[string]any{"name": "data", "free": "2Gi", "size": "200Gi"}}
	must(c.Update(ctx, lvm))
	check("WaitingForStorageRelease")
	n.Labels[releaseData] = "true"
	check("StorageReleaseBlocked")
	n.Labels[releaseData] = release
	must(c.Update(ctx, n))
	consumer := &core.Pod{ObjectMeta: m.ObjectMeta{Name: "monitor", Namespace: "gpu", OwnerReferences: []m.OwnerReference{{Controller: ptr.To(true), APIVersion: "apps/v1", Kind: "DaemonSet", Name: "nvidia-dcgm-exporter-dra"}}}, Spec: core.PodSpec{NodeName: n.Name, ResourceClaims: []core.PodResourceClaim{{Name: "gpu"}}}}
	must(c.Create(ctx, consumer))
	check("ExcludingGPUOperators")
	if n.Labels["nvidia.com/gpu.deploy.dra-driver"] != "" || n.Labels["nvidia.com/gpu.deploy.dcgm-exporter-dra"] != "false" {
		t.Fatal("driver removed before monitoring claim released")
	}
	check("DrainRequired")
	must(c.Delete(ctx, consumer))
	check("ExcludingGPUOperators")
	for key := range exclusions() {
		if n.Labels[key] != "false" {
			t.Fatal(key)
		}
	}
	vendor := &core.Pod{ObjectMeta: m.ObjectMeta{Namespace: "gpu", Name: "daemon", OwnerReferences: []m.OwnerReference{{Controller: ptr.To(true), APIVersion: "apps/v1", Kind: "DaemonSet", Name: "nvidia-driver-daemonset"}}}, Spec: core.PodSpec{NodeName: n.Name}}
	must(c.Create(ctx, vendor))
	check("DrainRequired")
	must(c.Delete(ctx, vendor))
	check("PreparingWorker")
	var list batch.JobList
	must(c.List(ctx, &list))
	if len(list.Items) != 1 {
		t.Fatal("expected one job")
	}
	job := &list.Items[0]
	spec := job.Spec.Template.Spec
	if !spec.HostPID || spec.NodeSelector[releaseData] != release || *job.Spec.ActiveDeadlineSeconds < 3600 {
		t.Fatal("missing explicit storage release")
	}
	if !m.IsControlledBy(job, n) || spec.NodeName != n.Name || spec.NodeSelector[enrollment] != "true" || spec.NodeSelector["nvidia.com/gpu.deploy.operands"] != "false" || *spec.AutomountServiceAccountToken || !*spec.Containers[0].SecurityContext.Privileged {
		t.Fatal("invalid job")
	}
	check("PreparingWorker")
	job.UID = "job"
	must(c.Update(ctx, job))
	end := m.NewTime(time.Now().Add(-time.Second))
	job.Status.CompletionTime = &end
	job.Status.Succeeded = 1
	must(c.Status().Update(ctx, job))
	check("WaitingForStorageCapacity")
	lvm.Object["volumeGroups"] = []any{map[string]any{"name": "fp_vm", "free": "150Gi", "size": "200Gi"}}
	must(c.Update(ctx, lvm))
	check("VFIORequired")
	for i := 0; i < 2; i++ {
		inv.Devices[i].Driver = "vfio-pci"
	}
	check("RegisteringDevices")
	must(c.Get(ctx, client.ObjectKeyFromObject(k), k))
	pci := k.Spec.Configuration.PermittedHostDevices.PciHostDevices
	if len(pci) != 3 || pci[0] != other || pci[1].ResourceName != "example.org/gpu" || pci[2].ResourceName != "example.org/fabric" {
		t.Fatal(pci)
	}
	check("WaitingForDeviceCapacity")
	n.Status.Allocatable["example.org/gpu"] = resource.MustParse("1")
	n.Status.Allocatable["example.org/fabric"] = resource.MustParse("1")
	must(c.Status().Update(ctx, n))
	check("MissingJobResult")
	result := &core.Pod{ObjectMeta: m.ObjectMeta{Name: "prepared", Namespace: "ops", Labels: map[string]string{"batch.kubernetes.io/job-name": job.Name}, OwnerReferences: []m.OwnerReference{*m.NewControllerRef(job, batch.SchemeGroupVersion.WithKind("Job"))}}, Spec: spec}
	term := &core.ContainerStateTerminated{Message: "6"}
	result.Status = core.PodStatus{Phase: core.PodSucceeded, ContainerStatuses: []core.ContainerStatus{{State: core.ContainerState{Terminated: term}}}}
	must(c.Create(ctx, result))
	check("Prepared")
	check("Prepared")
	if n.Labels[releaseData] != "" || n.Labels[qualifiedLabel] != "pool" || n.Labels["keep"] != "yes" || n.Labels[diskGroup] != "6" {
		t.Fatal(n.Labels, n.Annotations)
	}
	n.Spec.Unschedulable = false
	n.Labels[qualifiedLabel] = "other"
	check("NoCompatibleProfile")
	delete(n.Labels, qualifiedLabel)
	must(c.Update(ctx, n))
	alternate := p.DeepCopy()
	alternate.Name = "alternate"
	alternate.ResourceVersion = ""
	alternate.Spec.Template.Spec.NodeSelector[qualifiedLabel] = "alternate"
	must(c.Create(ctx, alternate))
	check("AmbiguousProfiles")
	must(c.Delete(ctx, alternate))
	check("RestoringQualification")
	must(c.Get(ctx, client.ObjectKeyFromObject(n), n))
	if n.Labels[qualifiedLabel] != "pool" {
		t.Fatal("missing qualification after repair")
	}
	version := n.ResourceVersion
	check("")
	if n.ResourceVersion != version {
		t.Fatal("repeated qualification changed the node")
	}
	h := &api.FairportVMHost{ObjectMeta: m.ObjectMeta{Name: n.Name, OwnerReferences: []m.OwnerReference{*m.NewControllerRef(n, core.SchemeGroupVersion.WithKind("Node"))}}, Status: assess(n, inv, pci, time.Now())}
	must(c.Create(ctx, h))
	a := run{Reconciler: &Reconciler{Client: c, Discovery: true}, ctx: ctx, p: plan{GPUs: 1, Accelerators: p.Spec.Accelerators, TemplateSpec: *p.Spec.Template.Spec.DeepCopy()}, s: &api.FairportVMStatus{}, v: &api.FairportVM{}}
	delete(a.p.Domain.Resources.Requests, "gpu")
	if ok, err := a.eligible(n); err != nil || !ok {
		t.Fatal("not eligible", err)
	}
	for _, action := range []string{"import", "resize"} {
		pod := a.pod(action).Spec
		sc := pod.Containers[0].SecurityContext
		if *sc.RunAsUser != 107 || *sc.RunAsGroup != 6 || !*sc.RunAsNonRoot || *sc.AllowPrivilegeEscalation || len(sc.Capabilities.Add) != 0 || *pod.AutomountServiceAccountToken {
			t.Fatal(sc)
		}
		for _, v := range pod.Volumes {
			if v.HostPath != nil {
				t.Fatal("host devices exposed")
			}
		}
	}
	if a.render(true).Spec.Template.Spec.NodeSelector[enrollment] != "true" {
		t.Fatal("guest lacks enrollment constraint")
	}
	v := &api.FairportVM{ObjectMeta: m.ObjectMeta{Namespace: "tenant", Name: "guest", UID: "reserved"}, Status: api.FairportVMStatus{NodeUID: string(n.UID), NodeName: n.Name, DiskID: "disk"}}
	v.Spec.Profile = p.Name
	must(c.Create(ctx, v))
	lock.ResourceVersion = ""
	lock.Immutable = ptr.To(true)
	lock.Data = map[string]string{"tenant": v.Namespace, "vm": v.Name}
	lock.Labels = map[string]string{owner: string(v.UID)}
	must(c.Create(ctx, lock))
	lvm.Object["volumeGroups"] = []any{map[string]any{"name": "fp_vm", "free": "2Gi", "size": "200Gi"}}
	must(c.Update(ctx, lvm))
	n.Labels[releaseData] = release
	check("StorageReleaseBlocked")
	delete(n.Labels, releaseData)
	n.Status.NodeInfo.BootID = "replacement"
	if ok, err := a.eligible(n); err != nil || ok {
		t.Fatal("prior boot allowed", err)
	}
	must(c.Update(ctx, n))
	n.Status.NodeInfo.BootID = "replacement"
	must(c.Status().Update(ctx, n))
	inv.Devices[0].Address = "0000:05:00.0"
	check("HardwareChanged")
	inv.Devices[0].Address = "0000:01:00.0"
	check("Recovering")
	if !recovering(n) {
		t.Fatal("missing recovery taint")
	}
	deployment := &apps.Deployment{ObjectMeta: m.ObjectMeta{Name: "fp-disk", Namespace: r.Namespace, UID: "deploy", Labels: map[string]string{owner: string(v.UID)}}}
	rs := &apps.ReplicaSet{ObjectMeta: m.ObjectMeta{Name: "disk-rs", Namespace: r.Namespace, UID: "rs", OwnerReferences: []m.OwnerReference{*m.NewControllerRef(deployment, apps.SchemeGroupVersion.WithKind("Deployment"))}}}
	opener := &core.Pod{ObjectMeta: m.ObjectMeta{Name: "opener", Namespace: r.Namespace, Labels: map[string]string{"compute.fairport.ai/disk": v.Status.DiskID}, OwnerReferences: []m.OwnerReference{*m.NewControllerRef(rs, apps.SchemeGroupVersion.WithKind("ReplicaSet"))}}, Spec: core.PodSpec{NodeName: n.Name}}
	must(c.Create(ctx, opener))
	check("DrainRequired")
	must(c.Create(ctx, deployment))
	must(c.Create(ctx, rs))
	check("PreparingWorker")
	restore := &batch.Job{}
	must(c.Get(ctx, client.ObjectKey{Name: preparationID(n), Namespace: r.Namespace}, restore))
	recovery := restore.Spec.Template.Spec
	if !recovery.HostPID {
		t.Fatal("GPU recovery needs host PID visibility for systemd")
	}
	if recovery.NodeSelector[releaseData] != "" || *restore.Spec.ActiveDeadlineSeconds != 300 {
		t.Fatal("unexpected release on recovery")
	}
	for _, env := range recovery.Containers[0].Env {
		if env.Name == "RELEASE_DATA" {
			t.Fatal("recovery must not pass an LV to the release script")
		}
	}
	if r.preparationJob(n, "cpu", nil).Spec.Template.Spec.HostPID {
		t.Fatal("CPU-only preparation should keep its own PID namespace")
	}
	restore.UID = "boot-job"
	must(c.Update(ctx, restore))
	restore.Status = job.Status
	must(c.Status().Update(ctx, restore))
	result.ResourceVersion = ""
	result.Name = "recovered"
	result.Labels["batch.kubernetes.io/job-name"] = restore.Name
	result.OwnerReferences = []m.OwnerReference{*m.NewControllerRef(restore, batch.SchemeGroupVersion.WithKind("Job"))}
	must(c.Create(ctx, result))
	check("Prepared")
	if recovering(n) {
		t.Fatal("recovery taint leaked")
	}
	check("")
	delete(n.Labels, enrollment)
	must(c.Update(ctx, n))
	if ok, err := a.eligible(n); ok || err != nil {
		t.Fatal("removed enrollment accepted", err)
	}
	reason, err := r.withdraw(ctx, n)
	if err != nil || reason != "Draining" || n.Labels[qualifiedLabel] == "" {
		t.Fatal(reason, err)
	}
	must(c.Delete(ctx, opener))
	must(c.Delete(ctx, lock))
	reason, err = r.withdraw(ctx, n)
	if err != nil || reason != "Retired" || n.Labels[qualifiedLabel] != "" || n.Labels["nvidia.com/gpu.deploy.operands"] != "false" {
		t.Fatal(reason, err)
	}
	devices, err := discovery.Candidates(inv)
	must(err)
	duplicate := p.DeepCopy()
	duplicate.Name = "duplicate"
	duplicate.Spec.Template.Spec.NodeSelector[qualifiedLabel] = "another"
	if _, _, reason := selectPool(n, []api.VMProfile{*p, *duplicate}, devices, pci, 200, nil); reason != "AmbiguousProfiles" {
		t.Fatal(reason)
	}
	if _, _, reason := selectPool(n, []api.VMProfile{*p}, devices, pci, 128, nil); reason != "NoCompatibleProfile" {
		t.Fatal(reason)
	}
	duplicate.Annotations = map[string]string{"compute.fairport.ai/gpu-selector": "CAFE:1111"}
	if name, _, reason := selectPool(n, []api.VMProfile{*duplicate, *p}, devices, pci, 200, nil); reason != "" || name != "pool" {
		t.Fatal(name, reason)
	}
	for _, dim := range []core.ResourceName{"cpu", "memory", "gpu"} {
		bad := p.DeepCopy()
		bad.Spec.Template.Spec.Domain.Resources.Requests[dim] = resource.MustParse("1000Gi")
		if _, _, reason := selectPool(n, []api.VMProfile{*bad}, devices, pci, 200, nil); !strings.HasPrefix(reason, "NoCompatible") {
			t.Fatal(dim, reason)
		}
	}
	for _, old := range []kv.PciHostDevice{{PCIVendorSelector: "CAFE:0001", ResourceName: "example.org/conflict"}, {PCIVendorSelector: "CAFE:0001", ResourceName: "example.org/gpu", ExternalResourceProvider: true}} {
		if _, err := mappings(p, devices, []kv.PciHostDevice{old}); err == nil {
			t.Fatal("accepted conflicting mapping")
		}
	}
}
