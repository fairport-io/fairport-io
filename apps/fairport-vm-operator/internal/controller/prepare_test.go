package controller

import (
	"context"
	"testing"
	"time"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	"github.com/fairport-io/fairport-io/apps/fairport-vm-operator/internal/discovery"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kv "kubevirt.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestWorkerPreparation(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	api.AddToScheme(scheme)
	for _, add := range []func(*runtime.Scheme) error{core.AddToScheme, batch.AddToScheme, kv.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	n := &core.Node{ObjectMeta: m.ObjectMeta{Name: "worker", UID: "first", Labels: map[string]string{hostLabel: "worker", "kubernetes.io/os": "linux", enrollment: "gpu", "keep": "yes"}}}
	n.Status.NodeInfo.BootID = "boot"
	n.Status.Conditions = []core.NodeCondition{{Type: core.NodeReady, Status: core.ConditionTrue}}
	p := &api.VMProfile{ObjectMeta: m.ObjectMeta{Name: "gpu", UID: "profile"}}
	p.Spec.Template.Spec.NodeSelector = map[string]string{qualifiedLabel: "pool"}
	p.Spec.Template.Spec.Domain.Resources.Requests = core.ResourceList{"gpu": resource.MustParse("1")}
	p.Spec.Accelerators = &api.Accelerators{GPUResource: "example.org/gpu", FabricResource: "example.org/fabric", FabricCount: 1}
	other := kv.PciHostDevice{PCIVendorSelector: "DEAD:0001", ResourceName: "example.org/other", ExternalResourceProvider: true}
	k := &kv.KubeVirt{ObjectMeta: m.ObjectMeta{Name: "kv", Namespace: "kubevirt"}}
	k.Spec.Configuration.PermittedHostDevices = &kv.PermittedHostDevices{PciHostDevices: []kv.PciHostDevice{other}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(n, p, k).WithIndex(&core.Pod{}, "spec.nodeName", func(o client.Object) []string { return []string{o.(*core.Pod).Spec.NodeName} }).Build()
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
		if got != reason || err != nil && reason != "DrainRequired" {
			t.Fatalf("got %s (%v), want %s", got, err, reason)
		}
	}
	check("DrainRequired")
	n.Spec.Unschedulable = true
	must(c.Update(ctx, n))
	lock := &core.ConfigMap{ObjectMeta: m.ObjectMeta{Name: "vm-worker", Namespace: "kubevirt"}}
	must(c.Create(ctx, lock))
	check("DrainRequired")
	must(c.Delete(ctx, lock))
	pod := &core.Pod{ObjectMeta: m.ObjectMeta{Name: "busy", Namespace: "tenant"}, Spec: core.PodSpec{NodeName: n.Name}}
	must(c.Create(ctx, pod))
	check("DrainRequired")
	must(c.Delete(ctx, pod))
	check("ExcludingGPUOperators")
	for key := range exclusions() {
		if n.Labels[key] != "false" {
			t.Fatal(key)
		}
	}
	check("PreparingWorker")
	var list batch.JobList
	must(c.List(ctx, &list))
	if len(list.Items) != 1 {
		t.Fatal("expected one job")
	}
	job := &list.Items[0]
	spec := job.Spec.Template.Spec
	if !m.IsControlledBy(job, n) || spec.NodeName != n.Name || spec.NodeSelector[enrollment] != p.Name || spec.NodeSelector["nvidia.com/gpu.deploy.operands"] != "false" || *spec.AutomountServiceAccountToken || !*spec.Containers[0].SecurityContext.Privileged {
		t.Fatal("invalid job")
	}
	check("PreparingWorker")
	job.UID = "job"
	must(c.Update(ctx, job))
	end := m.NewTime(time.Now().Add(-time.Second))
	job.Status.CompletionTime = &end
	job.Status.Succeeded = 1
	must(c.Status().Update(ctx, job))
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
	n.Status.Allocatable = core.ResourceList{"example.org/gpu": resource.MustParse("1"), "example.org/fabric": resource.MustParse("1")}
	must(c.Status().Update(ctx, n))
	check("MissingJobResult")
	result := &core.Pod{ObjectMeta: m.ObjectMeta{Name: "prepared", Namespace: "ops", Labels: map[string]string{"batch.kubernetes.io/job-name": job.Name}, OwnerReferences: []m.OwnerReference{*m.NewControllerRef(job, batch.SchemeGroupVersion.WithKind("Job"))}}, Spec: spec}
	term := &core.ContainerStateTerminated{Message: "6"}
	result.Status = core.PodStatus{Phase: core.PodSucceeded, ContainerStatuses: []core.ContainerStatus{{State: core.ContainerState{Terminated: term}}}}
	must(c.Create(ctx, result))
	check("Prepared")
	check("Prepared")
	if n.Labels[qualifiedLabel] != "pool" || n.Labels["keep"] != "yes" || n.Labels[diskGroup] != "6" {
		t.Fatal(n.Labels, n.Annotations)
	}
	n.Spec.Unschedulable = false
	check("")
	h := &api.FairportVMHost{ObjectMeta: m.ObjectMeta{Name: n.Name, OwnerReferences: []m.OwnerReference{*m.NewControllerRef(n, core.SchemeGroupVersion.WithKind("Node"))}}, Status: assess(n, inv, pci, time.Now())}
	must(c.Create(ctx, h))
	a := run{Reconciler: &Reconciler{Client: c, Discovery: true, Preparation: true}, ctx: ctx, p: plan{GPUs: 1, Accelerators: p.Spec.Accelerators}, s: &api.FairportVMStatus{}, v: &api.FairportVM{}}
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
	n.Status.NodeInfo.BootID = "replacement"
	if ok, err := a.eligible(n); err != nil || ok {
		t.Fatal("prior boot allowed", err)
	}
	check("DrainRequired")
	devices, err := discovery.Candidates(inv)
	must(err)
	for _, old := range []kv.PciHostDevice{{PCIVendorSelector: "CAFE:0001", ResourceName: "example.org/conflict"}, {PCIVendorSelector: "CAFE:0001", ResourceName: "example.org/gpu", ExternalResourceProvider: true}} {
		if _, err := mappings(p, devices, []kv.PciHostDevice{old}); err == nil {
			t.Fatal("accepted conflicting mapping")
		}
	}
}
