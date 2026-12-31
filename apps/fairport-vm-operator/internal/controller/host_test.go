package controller

import (
	"context"
	"encoding/json"
	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	kv "kubevirt.io/api/core/v1"
	"net/http"
	"net/http/httptest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"testing"
	"time"
)

func TestHostEligibility(t *testing.T) {
	n := &core.Node{ObjectMeta: m.ObjectMeta{Name: "worker", UID: "first", Labels: map[string]string{hostLabel: "worker", qualifiedLabel: "pool"}}}
	n.Status.Conditions = []core.NodeCondition{{Type: core.NodeReady, Status: core.ConditionTrue}}
	n.Status.Allocatable = core.ResourceList{"example.org/gpu": resource.MustParse("1")}
	now := time.Now()
	inv := api.Inventory{ObservedAt: m.NewTime(now), Devices: []api.HostDevice{{Address: "gpu", Driver: "vfio-pci", Group: "1", Role: "gpu", Isolated: true, Selector: "CAFE:0010", Resource: "forged"}}}
	allowed := []kv.PciHostDevice{{PCIVendorSelector: "cafe:0010", ResourceName: "example.org/gpu"}}
	s := assess(n, inv, allowed, now)
	if !s.Ready || s.Devices[0].Resource != "example.org/gpu" {
		t.Fatal(s)
	}
	h := &api.FairportVMHost{ObjectMeta: m.ObjectMeta{Name: n.Name, OwnerReferences: []m.OwnerReference{*m.NewControllerRef(n, core.SchemeGroupVersion.WithKind("Node"))}}, Status: s}
	scheme := runtime.NewScheme()
	api.AddToScheme(scheme)
	a := run{ctx: context.Background(), Reconciler: &Reconciler{Discovery: true, Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(h).Build()}, p: plan{GPUs: 1, Accelerators: &api.Accelerators{GPUResource: "example.org/gpu"}}}
	if ok, err := a.eligible(n); err != nil || !ok {
		t.Fatalf("valid host rejected: %v", err)
	}
	n.UID = "replacement"
	if ok, err := a.eligible(n); err != nil || ok {
		t.Fatal("accepted replaced host", err)
	}
	if assess(n, inv, allowed, now.Add(expiry)).Ready {
		t.Fatal("accepted stale inventory")
	}
	if assess(n, inv, []kv.PciHostDevice{}, now).Ready {
		t.Fatal("accepted unlisted GPU")
	}
	inv.Devices = append(inv.Devices, api.HostDevice{Address: "nic", Selector: "CAFE:0010", Role: "network", Driver: "vfio-pci"})
	if assess(n, inv, allowed, now).Ready {
		t.Fatal("accepted ambiguous VFIO selector")
	}
	vf := &inv.Devices[1]
	vf.Role, vf.Isolated, vf.Group, vf.Selector = "ethernetVF", true, "2", "CAFE:BEEF"
	if assess(n, inv, allowed, now).Ready {
		t.Fatal("accepted VF without protected enrollment")
	}
	n.Labels[protected+"rdma"] = "true"
	if !assess(n, inv, allowed, now).Ready {
		t.Fatal("rejected isolated VF")
	}
	vf.Group = "1"
	if assess(n, inv, allowed, now).Ready {
		t.Fatal("shared group accepted")
	}
}

func TestHostReportSource(t *testing.T) {
	scheme := runtime.NewScheme()
	api.AddToScheme(scheme)
	for _, add := range []func(*runtime.Scheme) error{core.AddToScheme, apps.AddToScheme, kv.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	labels := map[string]string{"app": "scan"}
	n := &core.Node{ObjectMeta: m.ObjectMeta{Name: "worker", UID: "node", Labels: map[string]string{discoverLabel: "true"}}}
	n.Status.Conditions = []core.NodeCondition{{Type: core.NodeReady, Status: core.ConditionTrue}}
	ds := &apps.DaemonSet{ObjectMeta: m.ObjectMeta{Namespace: "ops", Name: "scanner", UID: "trusted"}}
	ds.Spec.Selector = &m.LabelSelector{MatchLabels: labels}
	p := &core.Pod{ObjectMeta: m.ObjectMeta{Name: "scanner-1", Namespace: "ops", Labels: labels}, Spec: core.PodSpec{NodeName: n.Name}, Status: core.PodStatus{Phase: core.PodRunning}}
	k := &kv.KubeVirt{ObjectMeta: m.ObjectMeta{Namespace: "kubevirt", Name: "kv"}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(n, p, ds, k).WithStatusSubresource(&api.FairportVMHost{}).WithIndex(p, "spec.nodeName", func(o client.Object) []string { return []string{o.(*core.Pod).Spec.NodeName} }).Build()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/ops/pods/scanner-1/log" || r.URL.Query().Get("container") != "discover" || r.URL.Query().Get("tailLines") != "1" {
			t.Error(r.URL)
		}
		json.NewEncoder(w).Encode(api.Inventory{ObservedAt: m.Now()})
	}))
	defer server.Close()
	cli, err := coreclient.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	r := HostReconciler{Client: c, Namespace: "ops", DaemonSet: ds.Name, Pods: cli.Pods("ops")}
	ctx := context.Background()
	key := client.ObjectKey{Name: n.Name}
	check := func(ready bool) {
		t.Helper()
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
			t.Fatal(err)
		}
		h := &api.FairportVMHost{}
		if err := c.Get(ctx, key, h); err != nil || h.Status.Ready != ready {
			t.Fatal(err, h.Status)
		}
	}
	check(false)
	p.OwnerReferences = []m.OwnerReference{*m.NewControllerRef(ds, apps.SchemeGroupVersion.WithKind("DaemonSet"))}
	if err = c.Update(ctx, p); err != nil {
		t.Fatal(err)
	}
	check(true)
}
