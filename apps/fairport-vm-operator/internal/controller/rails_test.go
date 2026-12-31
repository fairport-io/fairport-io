package controller

import (
	"fmt"
	"strings"
	"testing"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	kv "kubevirt.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

func TestVLANOrder(t *testing.T) {
	for i, want := range []int32{1601, 1611, 1602, 1612, 1603, 1613, 1604, 1614, 1605, 1615, 1606, 1616, 1607, 1617, 1608, 1618} {
		if got := vlan(1601, i); got != want {
			t.Fatalf("%s: got %d, want %d", portName(i), got, want)
		}
	}
}

func TestRailNetworkData(t *testing.T) {
	r := rails{First: 4061, Host: 254}
	s := &kv.VirtualMachineInstanceSpec{Networks: []kv.Network{{Name: "front"}}, Volumes: make([]kv.Volume, 2)}
	s.Domain.Resources = kv.ResourceRequirements{Requests: core.ResourceList{}, Limits: core.ResourceList{}}
	s.Domain.Devices.Interfaces = []kv.Interface{{Name: "front"}}
	s.Volumes[1].CloudInitNoCloud = &kv.CloudInitNoCloudSource{}
	r.attach(s, "02:00:00:00:00:01")
	data := s.Volumes[1].CloudInitNoCloud.NetworkData
	var cfg struct {
		Version   int
		Ethernets map[string]any
	}
	if len(data) > 2048 || yaml.UnmarshalStrict([]byte(data), &cfg) != nil || len(cfg.Ethernets) != 17 || !matchingRails(s, s) {
		t.Fatal(len(data), data)
	}
	altered := s.DeepCopy()
	delete(altered.Domain.Resources.Limits, "fairport.ai/be7b")
	if matchingRails(altered, s) {
		t.Fatal("accepted missing VF limit")
	}
	altered = s.DeepCopy()
	altered.Domain.Devices.Interfaces[1].SRIOV = nil
	if matchingRails(altered, s) {
		t.Fatal("accepted changed binding")
	}
}

func testNetworks(t *testing.T, c client.Client) {
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	r := TenantReconciler{Client: c, Namespace: "ops", Release: "manager", ServiceAccount: "custom", VLANRange: "1600-1657"}
	reconcile := func(name string) *api.VMTenant {
		key := client.ObjectKey{Name: name}
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
		must(err)
		x := &api.VMTenant{}
		must(c.Get(ctx, key, x))
		return x
	}
	for i, name := range []string{"one", "two", "three"} {
		must(c.Create(ctx, &api.VMTenant{ObjectMeta: m.ObjectMeta{Name: name}, Spec: api.TenantSpec{RDMA: true, AllowedProfiles: []string{"gpu"}}}))
		reconcile(name)
		x := reconcile(name)
		if i == 2 {
			if x.Status.Network != "" || meta.IsStatusConditionTrue(x.Status.Conditions, "Ready") {
				t.Fatal("pool exhaustion", x.Status)
			}
			continue
		}
		if x.Status.Network != fmt.Sprintf("rdma-%d", 1601+20*i) || !meta.IsStatusConditionTrue(x.Status.Conditions, "Ready") {
			t.Fatal(x.Status)
		}
	}
	tenant := reconcile("one")
	for _, name := range []string{"first", "second", "third"} {
		guest := &api.FairportVM{ObjectMeta: m.ObjectMeta{Name: name, Namespace: "one"}, Spec: api.FairportVMSpec{Profile: "gpu", CloudInit: api.CloudInit{UserDataSecretRef: core.LocalObjectReference{Name: "init"}}}}
		must(c.Create(ctx, guest))
		after := reconcile("one")
		if after.Status.NetworkUID != tenant.Status.NetworkUID || len(after.Status.Hosts) != len(tenant.Status.Hosts)+1 {
			t.Fatal(after.Status)
		}
		for id, slot := range tenant.Status.Hosts {
			if after.Status.Hosts[id] != slot {
				t.Fatal("address moved")
			}
		}
		tenant = after
		a := run{Reconciler: &Reconciler{Client: c}, v: guest, ctx: ctx, p: plan{Accelerators: &api.Accelerators{}}}
		must(a.loadRails(tenant))
		if a.p.Rails.First != 1601 || a.p.Rails.Host != int32(len(after.Status.Hosts)) {
			t.Fatal(a.p.Rails)
		}
		if err := a.loadRails(reconcile("two")); err == nil {
			t.Fatal("accepted another tenant")
		}
	}
	n := &api.TenantNetwork{}
	must(c.Get(ctx, client.ObjectKey{Name: tenant.Status.Network}, n))
	n.Spec.FirstVLAN += blockSize
	if c.Update(ctx, n) == nil {
		t.Fatal("changed VLAN block")
	}
	nad := &unstructured.Unstructured{}
	nad.SetAPIVersion("k8s.cni.cncf.io/v1")
	nad.SetKind("NetworkAttachmentDefinition")
	must(c.Get(ctx, client.ObjectKey{Namespace: "one", Name: "be7b"}, nad))
	config, _, _ := unstructured.NestedString(nad.Object, "spec", "config")
	for _, want := range []string{`"vlan":1618`, `"spoofchk":"on"`, `"trust":"off"`} {
		if !strings.Contains(config, want) {
			t.Fatal(config)
		}
	}
	must(unstructured.SetNestedField(nad.Object, "{}", "spec", "config"))
	must(c.Update(ctx, nad))
	if meta.IsStatusConditionTrue(reconcile("one").Status.Conditions, "Ready") {
		t.Fatal("accepted modified CNI")
	}
	must(c.Delete(ctx, tenant))
	if meta.FindStatusCondition(reconcile("one").Status.Conditions, "Ready").Reason != "GuestsRemain" {
		t.Fatal("released network with guests")
	}
	must(c.Get(ctx, client.ObjectKey{Name: tenant.Status.Network}, n))
	if n.DeletionTimestamp != nil {
		t.Fatal("active block released")
	}
}
