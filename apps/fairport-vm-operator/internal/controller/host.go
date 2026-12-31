package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/utils/ptr"
	kv "kubevirt.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const qualifiedLabel = "fairport.ai/vm-qualified"
const discoverLabel = "compute.fairport.ai/discovery"
const expiry = 90 * time.Second

type HostReconciler struct {
	client.Client
	Namespace, DaemonSet, Image, AppArmor string
	Pods                                  coreclient.PodInterface
}

func (r *HostReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	n := &core.Node{}
	if err := r.Get(ctx, req.NamespacedName, n); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	h := &api.FairportVMHost{}
	err := r.Get(ctx, req.NamespacedName, h)
	if err != nil && !kerr.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	managed := n.Labels[enrollment] == "true"
	if !managed && err == nil && m.IsControlledBy(h, n) && n.DeletionTimestamp == nil && (n.Labels[prepared] != "" || h.Status.Reason == "PreparingWorker" || h.Status.Reason == "RegisteringDevices" || h.Status.Reason == "WaitingForDeviceCapacity") {
		reason, withdrawErr := r.withdraw(ctx, n)
		h.Status.Ready = false
		h.Status.Reason = reason
		if err := r.Status().Update(ctx, h); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: 10 * time.Second}, withdrawErr
	}
	if (!managed && n.Labels[qualifiedLabel] == "" && n.Labels[discoverLabel] != "true") || n.DeletionTimestamp != nil {
		if err == nil && m.IsControlledBy(h, n) {
			return ctrl.Result{}, client.IgnoreNotFound(r.Delete(ctx, h, client.Preconditions{UID: &h.UID}))
		}
		return ctrl.Result{}, nil
	}
	if kerr.IsNotFound(err) {
		h.Name = n.Name
		h.OwnerReferences = []m.OwnerReference{*m.NewControllerRef(n, core.SchemeGroupVersion.WithKind("Node"))}
		h.OwnerReferences[0].BlockOwnerDeletion = nil
		if err = r.Create(ctx, h); err != nil {
			return ctrl.Result{}, err
		}
	}
	retry := ctrl.Result{RequeueAfter: 30 * time.Second}
	if !m.IsControlledBy(h, n) {
		return retry, fmt.Errorf("host inventory belongs to a different node UID")
	}
	inv, k, err := r.report(ctx, n)
	var allowed []kv.PciHostDevice
	if k != nil && k.Spec.Configuration.PermittedHostDevices != nil {
		allowed = append([]kv.PciHostDevice{}, k.Spec.Configuration.PermittedHostDevices.PciHostDevices...)
	}
	if err != nil {
		ctrl.LoggerFrom(ctx).Info("Waiting for discovery", "node", n.Name, "reason", err.Error())
	}
	h.Status = assess(n, inv, allowed, time.Now())
	if managed && err == nil {
		reason, prepErr := r.prepare(ctx, n, &h.Status, k)
		if prepErr != nil {
			ctrl.LoggerFrom(ctx).Error(prepErr, "Worker preparation blocked", "node", n.Name)
		}
		if reason != "" {
			h.Status.Ready = false
			h.Status.Reason = reason
		}
	}
	if err = r.Status().Update(ctx, h); err != nil {
		return ctrl.Result{}, err
	}
	return retry, nil
}

func (r *HostReconciler) report(ctx context.Context, n *core.Node) (api.Inventory, *kv.KubeVirt, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var empty api.Inventory
	ds := &apps.DaemonSet{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: r.DaemonSet}, ds); err != nil {
		return empty, nil, err
	}
	pods := &core.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(r.Namespace), client.MatchingLabels(ds.Spec.Selector.MatchLabels), client.MatchingFields{"spec.nodeName": n.Name}); err != nil {
		return empty, nil, err
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		if !m.IsControlledBy(p, ds) || p.DeletionTimestamp != nil || p.Status.Phase != core.PodRunning || p.CreationTimestamp.Before(&n.CreationTimestamp) {
			continue
		}
		data, err := r.Pods.GetLogs(p.Name, &core.PodLogOptions{Container: "discover", TailLines: ptr.To(int64(1)), LimitBytes: ptr.To(int64(256 << 10))}).DoRaw(ctx)
		if err != nil {
			return empty, nil, err
		}
		var inv api.Inventory
		if err = json.Unmarshal(data, &inv); err != nil {
			return empty, nil, fmt.Errorf("invalid discovery report")
		}
		var list kv.KubeVirtList
		if err = r.List(ctx, &list, client.InNamespace("kubevirt")); err != nil {
			return empty, nil, err
		}
		if len(list.Items) != 1 {
			return empty, nil, fmt.Errorf("expected one KubeVirt installation")
		}
		return inv, &list.Items[0], nil
	}
	return empty, nil, fmt.Errorf("discovery pod unavailable")
}

var pciSelector = regexp.MustCompile("^[0-9A-F]{4}:[0-9A-F]{4}$")

func assess(n *core.Node, inv api.Inventory, allowed []kv.PciHostDevice, now time.Time) api.HostStatus {
	s := api.HostStatus{Inventory: inv, NodeUID: string(n.UID), Allocatable: n.Status.Allocatable, Reason: "WaitingForReport"}
	if !fresh(s, now) {
		return s
	}
	s.Reason = "InventoryReady"
	groups := map[string]bool{}
	addresses := map[string]bool{}
	for i := range s.Devices {
		d := &s.Devices[i]
		d.Resource = ""
		if !pciSelector.MatchString(d.Selector) || d.Address == "" || addresses[d.Address] {
			s.Reason = "InvalidInventory"
		}
		addresses[d.Address] = true
		for _, a := range allowed {
			if strings.EqualFold(a.PCIVendorSelector, d.Selector) {
				if d.Resource != "" && d.Resource != a.ResourceName {
					s.Reason = "ConflictingMappings"
				}
				d.Resource = a.ResourceName
			}
		}
		switch d.Role {
		case "gpu":
			s.GPUs++
		case "fabric":
			s.Fabric++
		default:
			if d.Driver == "vfio-pci" {
				if n.Labels[protected+"rdma"] == "true" && d.Role == "ethernetVF" && d.Isolated && d.Group != "" && d.Resource == "" && !groups[d.Group] {
					groups[d.Group] = true
					continue
				}
				s.Reason = "UnverifiedVFIO"
			}
			continue
		}
		if d.Driver != "vfio-pci" || !d.Isolated || d.Group == "" || groups[d.Group] {
			s.Reason = "DeviceNotIsolated"
		}
		groups[d.Group] = true
		if allowed != nil && d.Resource == "" {
			s.Reason = "DeviceNotPermitted"
		}
	}
	ready := false
	for _, c := range n.Status.Conditions {
		if c.Type == core.NodeReady {
			ready = c.Status == core.ConditionTrue
		}
	}
	if !ready || n.Spec.Unschedulable {
		s.Reason = "NodeUnavailable"
	}
	s.Ready = s.Reason == "InventoryReady"
	return s
}

func fresh(s api.HostStatus, now time.Time) bool {
	age := now.Sub(s.ObservedAt.Time)
	return age >= -5*time.Second && age < expiry
}

func launchProvider(n *core.Node) string {
	tdx := n.Labels[kv.TDXLabel] == "true"
	snp := n.Labels[kv.SEVSNPLabel] == "true"
	if tdx == snp {
		return ""
	}
	if tdx {
		return "TDX"
	}
	return "SEV-SNP"
}

func (a *run) eligible(n *core.Node) (bool, error) {
	if want := a.p.LaunchProvider; want != "" {
		got := launchProvider(n)
		if got == "" || (want != "Auto" && got != want) {
			return false, nil
		}
	}
	if !matches(n, a.p) {
		return false, nil
	}
	hw := a.p.Accelerators
	_, hasLabel := n.Labels[enrollment]
	managed := hasLabel || n.Labels[prepared] != ""
	if managed && (!a.Discovery || n.Labels[enrollment] != "true" || n.Labels["fairport.io/vm"] == "true" || n.Labels[prepared] != preparationID(n)) {
		return false, nil
	}
	if a.p.Rails != nil {
		if !managed || !a.Discovery || n.Labels[protected+"rdma"] != "true" {
			return false, nil
		}
		for i := range ports {
			count := n.Status.Allocatable[core.ResourceName(resourceName(i))]
			if count.Value() != 1 {
				return false, nil
			}
		}
	}
	if !managed && (hw == nil || !a.Discovery) {
		return true, nil
	}
	h := &api.FairportVMHost{}
	if err := a.Get(a.ctx, client.ObjectKey{Name: n.Name}, h); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	s := h.Status
	if !m.IsControlledBy(h, n) || s.NodeUID != string(n.UID) || !s.Ready || !fresh(s, time.Now()) || int64(s.GPUs) != a.p.GPUs || hw != nil && s.Fabric != hw.FabricCount {
		return false, nil
	}
	if a.p.Rails != nil {
		count := 0
		for _, d := range s.Devices {
			if d.Role == "ethernetVF" && d.Driver == "vfio-pci" && d.Isolated {
				count++
			}
		}
		if count != ports {
			return false, nil
		}
	}
	if managed {
		if a.s.DiskID == "" {
			free, err := capacityGiB(a.ctx, a.Client, n.Name, false)
			if err != nil || free < a.requestGiB+1 {
				return false, err
			}
		}
		gid, err := strconv.ParseInt(n.Labels[diskGroup], 10, 32)
		if err != nil || gid <= 0 {
			return false, nil
		}
		a.diskGID = &gid
	}
	if hw == nil {
		return s.Fabric == 0, nil
	}
	for _, d := range s.Devices {
		if a.gpuSelector != "" && d.Role == "gpu" && !strings.EqualFold(a.gpuSelector, d.Selector) {
			return false, nil
		}
		if managed && (d.Role == "gpu" || d.Role == "fabric") && d.Resource == "" {
			return false, nil
		}
		if d.Resource != "" && (d.Role == "gpu" && d.Resource != string(hw.GPUResource) || d.Role == "fabric" && d.Resource != string(hw.FabricResource)) {
			return false, nil
		}
	}
	return true, nil
}
