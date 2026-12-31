package controller

import (
	"bytes"
	"context"
	"encoding/json"
	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	apps "k8s.io/api/apps/v1"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	storage "k8s.io/api/storage/v1"
	ext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	clientgo "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	kv "kubevirt.io/api/core/v1"
	"os"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"
	"strings"
	"testing"
)

// envtest has no kube-controller-manager. Emulate garbage collection only in this test.
type simulatedGC struct{ client.Client }

func (c simulatedGC) Delete(ctx context.Context, obj client.Object, options ...client.DeleteOption) error {
	if err := c.Client.Delete(ctx, obj, options...); err != nil {
		return err
	}
	err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj)
	if kerr.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if obj.GetDeletionTimestamp() != nil {
		obj.SetFinalizers(nil)
		return c.Update(ctx, obj)
	}
	return nil
}

func stub(group, version, kind, plural string) *ext.CustomResourceDefinition {
	return &ext.CustomResourceDefinition{ObjectMeta: m.ObjectMeta{Name: plural + "." + group}, Spec: ext.CustomResourceDefinitionSpec{
		Group: group, Scope: ext.NamespaceScoped, Names: ext.CustomResourceDefinitionNames{Kind: kind, Plural: plural},
		Versions: []ext.CustomResourceDefinitionVersion{{Name: version, Served: true, Storage: true, Schema: &ext.CustomResourceValidation{OpenAPIV3Schema: &ext.JSONSchemaProps{Type: "object", XPreserveUnknownFields: ptr.To(true)}}}}}}
}
func TestLifecycle(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS for integration")
	}
	dir := os.Getenv("CRD_DIR")
	if dir == "" {
		dir = "../../../../charts/fairport-vm-operator/crds"
	}
	env := envtest.Environment{CRDDirectoryPaths: []string{dir}, ErrorIfCRDPathMissing: true, CRDs: []*ext.CustomResourceDefinition{
		stub("k8s.cni.cncf.io", "v1", "NetworkAttachmentDefinition", "network-attachment-definitions"), stub("cilium.io", "v2", "CiliumNetworkPolicy", "ciliumnetworkpolicies"), stub("kubevirt.io", "v1", "VirtualMachine", "virtualmachines"), stub("kubevirt.io", "v1", "VirtualMachineInstance", "virtualmachineinstances")}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := env.Start()
	must(err)
	defer env.Stop()
	cfg.QPS = 500
	cfg.Burst = 500
	s := runtime.NewScheme()
	must(clientgo.AddToScheme(s))
	must(kv.AddToScheme(s))
	api.AddToScheme(s)
	real, err := client.New(cfg, client.Options{Scheme: s})
	must(err)
	c := simulatedGC{real}
	ctx := context.Background()
	for _, ns := range []string{"kubevirt", "ops"} {
		must(c.Create(ctx, &core.Namespace{ObjectMeta: m.ObjectMeta{Name: ns}}))
	}
	t.Run("tenant networks", func(t *testing.T) { testNetworks(t, real) })
	ns := "example-tenant"
	tenants := TenantReconciler{Client: real, Namespace: "ops", Release: "manager", ServiceAccount: "custom"}
	tenant := &api.VMTenant{}
	binding := &rbac.RoleBinding{}
	reconcileTenant := func() {
		_, err := tenants.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKey{Name: ns}})
		must(err)
	}
	for _, file := range []string{"storage", "cpu", "vm"} {
		if file == "vm" {
			reconcileTenant()
			reconcileTenant()
			must(real.Get(ctx, client.ObjectKey{Name: ns}, tenant))
			if !meta.IsStatusConditionTrue(tenant.Status.Conditions, "Ready") || tenant.Status.NamespaceUID == "" {
				t.Fatal(tenant.Status)
			}
			must(real.Get(ctx, client.ObjectKey{Namespace: ns, Name: "manager"}, binding))
			if binding.RoleRef.Name != "ops-manager-tenant" || len(binding.Subjects) != 1 || binding.Subjects[0].Name != "custom" || binding.Subjects[0].Namespace != "ops" {
				t.Fatal(binding)
			}
			must(real.Delete(ctx, binding))
			reconcileTenant()
			must(real.Get(ctx, client.ObjectKey{Namespace: ns, Name: "manager"}, binding))
		}
		data, err := os.ReadFile("../../examples/" + file + ".yaml")
		must(err)
		for _, doc := range strings.Split(string(data), "\n---\n") {
			o := &unstructured.Unstructured{}
			must(yaml.Unmarshal([]byte(doc), o))
			must(c.Create(ctx, o, client.FieldValidation("Strict")))
		}
	}
	must(c.Create(ctx, &core.Secret{ObjectMeta: m.ObjectMeta{Name: "userdata-default", Namespace: ns}, Immutable: ptr.To(true), Data: map[string][]byte{"userdata": []byte("#cloud-config")}}))
	n := &core.Node{ObjectMeta: m.ObjectMeta{Name: "worker", Labels: map[string]string{hostLabel: "worker", "fairport.ai/vm-qualified": "cpu-small", "kubevirt.io/cpumanager": "true"}}}
	must(c.Create(ctx, n))
	n.Status = core.NodeStatus{Allocatable: core.ResourceList{"cpu": resource.MustParse("32"), "memory": resource.MustParse("64Gi")}, Conditions: []core.NodeCondition{{Type: core.NodeReady, Status: core.ConditionTrue}}}
	n.Status.NodeInfo.SystemUUID = "ABCDEF01-2345-6789-ABCD-EF0123456789"
	must(c.Status().Update(ctx, n))
	// No node lifecycle controller is running to clear the initial NotReady taint.
	n.Spec.Taints = nil
	must(c.Update(ctx, n))

	hosts := HostReconciler{Client: c, Namespace: "ops", DaemonSet: "scanner"}
	_, err = hosts.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKey{Name: n.Name}})
	must(err)
	host := &api.FairportVMHost{}
	must(c.Get(ctx, client.ObjectKey{Name: n.Name}, host))
	if host.Status.Ready || host.Status.Reason != "WaitingForReport" || !m.IsControlledBy(host, n) {
		t.Fatal(host.Status)
	}
	v := &api.FairportVM{}
	req := ctrl.Request{NamespacedName: client.ObjectKey{Namespace: ns, Name: "guest"}}
	get := func(o client.Object) bool {
		t.Helper()
		err := c.Get(ctx, client.ObjectKeyFromObject(o), o)
		if kerr.IsNotFound(err) {
			return false
		}
		must(err)
		return true
	}
	reconcile := func() bool {
		// Restart between every step, with no retained controller memory.
		r := Reconciler{Client: c, Namespace: "ops", Image: "test", Discovery: true}
		_, err := r.Reconcile(ctx, req)
		must(err)
		v = &api.FairportVM{}
		err = c.Get(ctx, req.NamespacedName, v)
		if kerr.IsNotFound(err) {
			return false
		}
		must(err)
		return true
	}
	// A class with immediate binding could allocate on a different node.
	class := &storage.StorageClass{ObjectMeta: m.ObjectMeta{Name: pool}}
	if !get(class) {
		t.Fatal("missing storage fixture")
	}
	must(c.Delete(ctx, class))
	class.ResourceVersion = ""
	class.UID = ""
	class.VolumeBindingMode = ptr.To(storage.VolumeBindingImmediate)
	must(c.Create(ctx, class))
	reconcile()
	reconcile()
	if v.Status.Phase != "Blocked" || v.Status.NodeName != "" || !strings.Contains(v.Status.Conditions[0].Message, "WaitForFirstConsumer") {
		t.Fatal(v.Status)
	}
	must(c.Delete(ctx, class))
	class.ResourceVersion = ""
	class.UID = ""
	class.VolumeBindingMode = ptr.To(storage.VolumeBindingWaitForFirstConsumer)
	must(c.Create(ctx, class))
	var oldPV string
	failWipe := false
	advance := func(phase string) {
		t.Helper()
		for step := 0; step < 80; step++ {
			if !reconcile() {
				if phase == "Deleted" {
					return
				}
				t.Fatal("unexpected deletion")
			}
			if v.Status.Phase == phase {
				return
			}
			if v.Status.Phase == "Blocked" {
				t.Fatal(v.Status.Conditions)
			}
			a := run{Reconciler: &Reconciler{Namespace: "ops"}, s: &v.Status, v: v}
			if a.s.DiskID == "" {
				continue
			}
			raw := a.claim(true)
			if get(raw) {
				if raw.Spec.VolumeName == "" {
					raw.Spec.VolumeName = "pvc-" + string(raw.UID)
					must(c.Update(ctx, raw))
					oldPV = raw.Spec.VolumeName
					pv := &core.PersistentVolume{ObjectMeta: m.ObjectMeta{Name: oldPV}, Spec: core.PersistentVolumeSpec{Capacity: raw.Spec.Resources.Requests, AccessModes: rwo, VolumeMode: ptr.To(core.PersistentVolumeBlock), PersistentVolumeSource: core.PersistentVolumeSource{CSI: &core.CSIPersistentVolumeSource{Driver: "local.csi.openebs.io", VolumeHandle: oldPV}}, ClaimRef: &core.ObjectReference{Name: raw.Name, Namespace: raw.Namespace, UID: raw.UID}}}
					must(c.Create(ctx, pv))
				}
				if raw.Status.Phase != core.ClaimBound || !raw.Status.Capacity.Storage().Equal(*raw.Spec.Resources.Requests.Storage()) {
					raw.Status.Phase = core.ClaimBound
					raw.Status.Capacity = raw.Spec.Resources.Requests
					must(c.Status().Update(ctx, raw))
				}
			} else if oldPV != "" {
				if get(a.key()) {
					t.Fatal("claim released before disk key")
				}
				pv := &core.PersistentVolume{ObjectMeta: m.ObjectMeta{Name: oldPV}}
				if get(pv) {
					must(c.Delete(ctx, pv))
				}
				oldPV = ""
			}
			guest := a.claim(false)
			if get(guest) && get(a.guestPV()) && guest.Status.Phase != core.ClaimBound {
				guest.Status.Phase = core.ClaimBound
				must(c.Status().Update(ctx, guest))
			}
			d := a.opener()
			if get(d) && d.Status.ReadyReplicas == 0 {
				d.Status = apps.DeploymentStatus{ReadyReplicas: 1, Replicas: 1, ObservedGeneration: d.Generation}
				must(c.Status().Update(ctx, d))
			}
			for _, action := range []string{"format", "import", "close", "resize", "wipe", "erase"} {
				j := a.task(action)
				if !get(j) || len(j.Status.Conditions) > 0 {
					continue
				}
				cond := batch.JobComplete
				if action == "erase" && failWipe {
					cond = batch.JobFailed
				}
				precursor := batch.JobSuccessCriteriaMet
				now := m.Now()
				j.Status.StartTime = &now
				if cond == batch.JobComplete {
					j.Status.Succeeded = 1
					j.Status.CompletionTime = &now
				} else {
					precursor = batch.JobFailureTarget
					j.Status.Failed = 1
				}
				j.Status.Conditions = []batch.JobCondition{{Type: precursor, Status: core.ConditionTrue}, {Type: cond, Status: core.ConditionTrue}}
				must(c.Status().Update(ctx, j))
			}
			vm := a.vm()
			if get(vm) && !vm.Status.Ready && *vm.Spec.RunStrategy == kv.RunStrategyAlways {
				vm.Status.Ready = true
				must(c.Update(ctx, vm))
			}
		}
		t.Fatalf("timeout waiting for %s: %+v", phase, v.Status)
	}
	advance("Running")
	a := run{Reconciler: &Reconciler{Namespace: "ops"}, s: &v.Status, v: v}
	svc := &core.Service{ObjectMeta: m.ObjectMeta{Name: "ssh-guest", Namespace: ns}}
	if !get(svc) || svc.Spec.Type != core.ServiceTypeClusterIP || svc.Spec.Selector[owner] != string(v.UID) || svc.Spec.Selector["kubevirt.io"] != "virt-launcher" || svc.Spec.Ports[0].Port != 22 || v.Status.SSHHost != "ssh-guest.example-tenant.svc" {
		t.Fatal("unexpected SSH endpoint")
	}
	v.Spec.Access.SSH.Enabled = false
	must(c.Update(ctx, v))
	advance("Running")
	if get(svc) || v.Status.SSHHost != "" {
		t.Fatal("disabled endpoint remains")
	}
	v.Spec.Access.SSH.Enabled = true
	must(c.Update(ctx, v))
	advance("Running")
	if !get(svc) {
		t.Fatal("missing restored endpoint")
	}
	raw := a.claim(true)
	if !get(raw) {
		t.Fatal("missing backing claim")
	}
	first := a.key()
	if !get(first) || len(first.Data["passphrase"]) != 32 {
		t.Fatal("missing key")
	}
	lock := a.reservation("worker")
	if !get(lock) {
		t.Fatal("missing reservation")
	}
	// A competing VM cannot steal the first guest's lock, even across restarts.
	original := req.NamespacedName
	rival := &api.FairportVM{ObjectMeta: m.ObjectMeta{Name: "other", Namespace: ns}, Spec: v.Spec}
	must(c.Create(ctx, rival))
	req.NamespacedName = client.ObjectKeyFromObject(rival)
	advance("Blocked")
	if v.Status.DiskID != "" || v.Status.NodeName != "" || !get(lock) {
		t.Fatal("double allocation")
	}
	must(real.Delete(ctx, v))
	advance("Deleted")
	req.NamespacedName = original
	advance("Running")
	v.Spec.RunStrategy = "Halted"
	must(c.Update(ctx, v))
	advance("Stopped")
	v.Spec.Storage.RootDisk.Size = "20Gi"
	must(c.Update(ctx, v))
	advance("Stopped")
	if v.Status.CapacityGiB != 20 || v.Status.KeyUID != string(first.UID) {
		t.Fatal(v.Status)
	}
	v.Spec.RunStrategy = "Always"
	must(c.Update(ctx, v))
	advance("Running")
	if v.Status.KeyUID != string(first.UID) {
		t.Fatal("restart replaced key")
	}
	v.Spec.RunStrategy = "Halted"
	must(c.Update(ctx, v))
	advance("Stopped")
	v.Spec.ReimageGeneration++
	must(c.Update(ctx, v))
	advance("Stopped")
	b := run{Reconciler: &Reconciler{Namespace: "ops"}, s: &v.Status, v: v}
	second := b.key()
	if get(first) || !get(second) || bytes.Equal(first.Data["passphrase"], second.Data["passphrase"]) {
		t.Fatal("expected key rotation")
	}
	audit := &core.ConfigMap{ObjectMeta: m.ObjectMeta{Namespace: "ops", Name: "sanitization-abcdef01-2345-6789-abcd-ef0123456789"}}
	var records []map[string]any
	if !get(audit) || json.Unmarshal([]byte(audit.Data["history.json"]), &records) != nil || len(records) != 1 || records[0]["method"] != "luks2-header-erase-verify" || records[0]["keyUID"] != string(first.UID) {
		t.Fatal(audit.Data)
	}
	a.Client, a.ctx = c, ctx
	version := audit.ResourceVersion
	must(a.recordWipe(n, raw, "luks2-header-erase-verify"))
	if !get(audit) || audit.ResourceVersion != version {
		t.Fatal("retry rewrote history")
	}
	audit.Data["history.json"] = "invalid"
	must(c.Update(ctx, audit))
	failWipe = true
	must(real.Delete(ctx, tenant))
	reconcileTenant()
	if !get(tenant) || !get(binding) || tenant.DeletionTimestamp == nil || meta.IsStatusConditionTrue(tenant.Status.Conditions, "Ready") {
		t.Fatal("tenant access released before VM cleanup")
	}
	must(real.Delete(ctx, v))
	advance("Blocked")
	if !get(lock) || !get(second) || !get(b.claim(true)) {
		t.Fatal("wipe failure released resources")
	}
	failed := b.task("erase")
	if !get(failed) {
		t.Fatal(v.Status)
	}
	must(c.Delete(ctx, failed))
	failWipe = false
	advance("Blocked")
	if !strings.Contains(v.Status.Conditions[0].Message, "invalid sanitization history") || !get(lock) || !get(second) || !get(b.claim(true)) {
		t.Fatal(v.Status)
	}
	seed, err := json.Marshal([]map[string]any{{"id": "image-1", "type": "bare-metal", "verified": true}, records[0]})
	must(err)
	audit.Data["history.json"] = string(seed)
	must(c.Update(ctx, audit))
	advance("Deleted")
	if !get(audit) || json.Unmarshal([]byte(audit.Data["history.json"]), &records) != nil || len(records) != 2 ||
		records[0]["keyUID"] != string(second.UID) || records[1]["id"] != "image-1" {
		t.Fatal(audit.Data)
	}
	if get(svc) || get(lock) || get(second) || get(b.claim(true)) {
		t.Fatal("leaked resources")
	}
	reconcileTenant()
	if get(tenant) || get(binding) || !get(&core.Namespace{ObjectMeta: m.ObjectMeta{Name: ns}}) {
		t.Fatal("expected only the Namespace to remain")
	}
}
