package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	core "k8s.io/api/core/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	kv "kubevirt.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const (
	ports              = 16
	blockSize          = 20
	networkFinalizer   = "compute.fairport.ai/rails"
	resourceAnnotation = "k8s.v1.cni.cncf.io/resourceName"
)

type rails struct {
	UID         string
	First, Host int32
}

func portName(i int) string     { return fmt.Sprintf("be%d%c", i/2, 'a'+i%2) }
func resourceName(i int) string { return "fairport.ai/" + portName(i) }

// Alternate planes per card. The B plane starts ten tags above A.
func vlan(first int32, i int) int32 { return first + int32(i/2+10*(i%2)) }
func blockName(first int32) string  { return fmt.Sprintf("rdma-%d", first) }

func (r *TenantReconciler) network(ctx context.Context, t *api.VMTenant) error {
	var first, last int32
	if _, err := fmt.Sscanf(r.VLANRange, "%d-%d", &first, &last); err != nil || fmt.Sprintf("%d-%d", first, last) != r.VLANRange || first <= 0 || first%blockSize != 0 || last > 4094 || first >= last {
		return fmt.Errorf("require a positive RDMA pool starting at a multiple of 20")
	}
	first++
	networks := &api.TenantNetworkList{}
	if err := r.List(ctx, networks); err != nil {
		return err
	}
	used := map[int32]bool{}
	var n *api.TenantNetwork
	for i := range networks.Items {
		block := &networks.Items[i]
		base := block.Spec.FirstVLAN
		if block.Name != blockName(base) || base%blockSize != 1 {
			return fmt.Errorf("invalid network block %s", block.Name)
		}
		used[base] = true
		if block.Spec.TenantUID == string(t.UID) {
			if n != nil || base < first || vlan(base, ports-1) > last {
				return fmt.Errorf("conflicting network reservation")
			}
			n = block
		}
	}
	if n == nil {
		if t.Status.Network != "" || t.Status.NetworkUID != "" {
			return fmt.Errorf("missing network reservation")
		}
		for used[first] {
			first += blockSize
		}
		if vlan(first, ports-1) > last {
			return fmt.Errorf("no complete RDMA VLAN block available")
		}
		n = &api.TenantNetwork{ObjectMeta: m.ObjectMeta{Name: blockName(first), Finalizers: []string{networkFinalizer}}, Spec: api.TenantNetworkSpec{Tenant: t.Name, TenantUID: string(t.UID), FirstVLAN: first}}
		// A single atomic Create wins the block. Reconcile a collision from a fresh list.
		if err := r.Create(ctx, n); err != nil {
			return err
		}
	}
	if !ownsBlock(t, n) || n.DeletionTimestamp != nil || !controllerutil.ContainsFinalizer(n, networkFinalizer) {
		return fmt.Errorf("network reservation changed")
	}
	t.Status.Network = n.Name
	t.Status.NetworkUID = string(n.UID)
	for i := range ports {
		if err := attachment(ctx, r.Client, t, n, i, true); err != nil {
			return err
		}
	}
	guests := &api.FairportVMList{}
	if err := r.List(ctx, guests, client.InNamespace(t.Name)); err != nil {
		return err
	}
	// Persist addresses in the same resourceVersion-guarded tenant status update.
	hosts := map[string]int32{}
	occupied := map[int32]bool{}
	for _, v := range guests.Items {
		id := string(v.UID)
		if slot, ok := t.Status.Hosts[id]; ok {
			if slot < 1 || slot > 254 || occupied[slot] {
				return fmt.Errorf("invalid RDMA host allocation")
			}
			hosts[id] = slot
			occupied[slot] = true
		}
	}
	for _, v := range guests.Items {
		id := string(v.UID)
		if hosts[id] != 0 {
			continue
		}
		var slot int32 = 1
		for occupied[slot] {
			slot++
		}
		if slot > 254 {
			return fmt.Errorf("no free RDMA address")
		}
		hosts[id] = slot
		occupied[slot] = true
	}
	if len(hosts) == 0 {
		hosts = nil
	}
	t.Status.Hosts = hosts
	return nil
}

func ownsBlock(t *api.VMTenant, n *api.TenantNetwork) bool {
	return n.Spec.FirstVLAN%blockSize == 1 && n.Spec.Tenant == t.Name && n.Spec.TenantUID == string(t.UID) && n.Name == blockName(n.Spec.FirstVLAN) &&
		(t.Status.Network == "" || t.Status.Network == n.Name && t.Status.NetworkUID == string(n.UID))
}

func attachment(ctx context.Context, c client.Client, t *api.VMTenant, n *api.TenantNetwork, i int, create bool) error {
	name := portName(i)
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion("k8s.cni.cncf.io/v1")
	obj.SetKind("NetworkAttachmentDefinition")
	obj.SetName(name)
	obj.SetNamespace(t.Name)
	config, _ := json.Marshal(map[string]any{"cniVersion": "0.3.1", "name": name, "type": "sriov", "vlan": vlan(n.Spec.FirstVLAN, i), "spoofchk": "on", "trust": "off", "link_state": "auto", "capabilities": map[string]bool{"mac": true}})
	err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj)
	if kerr.IsNotFound(err) && create {
		obj.SetAnnotations(map[string]string{resourceAnnotation: resourceName(i)})
		obj.SetOwnerReferences([]m.OwnerReference{*m.NewControllerRef(n, api.GroupVersion.WithKind("TenantNetwork"))})
		obj.Object["spec"] = map[string]any{"config": string(config)}
		return c.Create(ctx, obj)
	}
	if err != nil {
		return err
	}
	actual, _, err := unstructured.NestedString(obj.Object, "spec", "config")
	if err != nil || obj.GetDeletionTimestamp() != nil || !m.IsControlledBy(obj, n) || actual != string(config) || obj.GetAnnotations()[resourceAnnotation] != resourceName(i) {
		return fmt.Errorf("conflicting network attachment %s", name)
	}
	return nil
}

func (r *TenantReconciler) releaseNetwork(ctx context.Context, t *api.VMTenant) error {
	networks := &api.TenantNetworkList{}
	if err := r.List(ctx, networks); err != nil {
		return err
	}
	for i := range networks.Items {
		n := &networks.Items[i]
		if n.Spec.TenantUID != string(t.UID) {
			continue
		}
		if !ownsBlock(t, n) {
			return fmt.Errorf("cannot release foreign network")
		}
		// VM cleanup and the launcher CNI teardown must finish before VLAN reuse.
		for _, items := range []client.ObjectList{&kv.VirtualMachineList{}, &kv.VirtualMachineInstanceList{}, &core.PodList{}} {
			if err := r.List(ctx, items, client.InNamespace(t.Name), client.Limit(1)); err != nil {
				return err
			}
			if meta.LenList(items) > 0 {
				return pending
			}
		}
		if n.DeletionTimestamp == nil {
			if err := r.Delete(ctx, n, client.Preconditions{UID: &n.UID, ResourceVersion: &n.ResourceVersion}, client.PropagationPolicy(m.DeletePropagationForeground)); err != nil {
				return err
			}
			return pending
		}
		if controllerutil.RemoveFinalizer(n, networkFinalizer) {
			if err := r.Update(ctx, n); err != nil {
				return err
			}
		}
		return pending
	}
	return nil
}

func (a *run) loadRails(t *api.VMTenant) error {
	if t.Name != a.v.Namespace || t.Status.Network == "" || t.Status.NetworkUID == "" || a.p.Accelerators == nil {
		return fmt.Errorf("missing RDMA allocation or accelerator profile")
	}
	host := t.Status.Hosts[string(a.v.UID)]
	if host == 0 {
		return pending
	}
	n := &api.TenantNetwork{}
	if err := a.Get(a.ctx, client.ObjectKey{Name: t.Status.Network}, n); err != nil {
		return err
	}
	if !ownsBlock(t, n) || n.DeletionTimestamp != nil || !controllerutil.ContainsFinalizer(n, networkFinalizer) || host < 1 || host > 254 {
		return fmt.Errorf("invalid network allocation")
	}
	for i := range ports {
		if err := attachment(a.ctx, a.Client, t, n, i, false); err != nil {
			return err
		}
	}
	a.p.Rails = &rails{UID: string(n.UID), First: n.Spec.FirstVLAN, Host: host}
	return nil
}

func (r *rails) attach(s *kv.VirtualMachineInstanceSpec, front string) {
	// Multus needs kubelet allocations even without a resource injector webhook.
	res := s.Domain.Resources.DeepCopy()
	s.Domain.Resources = *res
	var data strings.Builder
	fmt.Fprintf(&data, "version: 2\nethernets:\n  front: {match: {macaddress: '%s'}, dhcp4: true}\n", front)
	for i := range ports {
		name := portName(i)
		key := core.ResourceName(resourceName(i))
		res.Requests[key], res.Limits[key] = resource.MustParse("1"), resource.MustParse("1")
		subnet := int(vlan(r.First, i))
		mac := fmt.Sprintf("02:00:00:%02x:%02x:%02x", subnet/256, subnet%256, r.Host)
		s.Networks = append(s.Networks, kv.Network{Name: name, NetworkSource: kv.NetworkSource{Multus: &kv.MultusNetwork{NetworkName: name}}})
		s.Domain.Devices.Interfaces = append(s.Domain.Devices.Interfaces, kv.Interface{Name: name, MacAddress: mac, InterfaceBindingMethod: kv.InterfaceBindingMethod{SRIOV: &kv.InterfaceSRIOV{}}})
		fmt.Fprintf(&data, "  %s: {match: {macaddress: '%s'}, set-name: %s, mtu: 9000, addresses: [10.%d.%d.%d/24]}\n", name, mac, name, 128+subnet/256, subnet%256, r.Host)
	}
	s.Volumes[1].CloudInitNoCloud.NetworkData = data.String()
}

func matchingRails(got, want *kv.VirtualMachineInstanceSpec) bool {
	if len(got.Networks) != ports+1 || len(got.Domain.Devices.Interfaces) != ports+1 || got.Volumes[1].CloudInitNoCloud == nil || got.Volumes[1].CloudInitNoCloud.NetworkData != want.Volumes[1].CloudInitNoCloud.NetworkData {
		return false
	}
	for i := 1; i <= ports; i++ {
		key := core.ResourceName(resourceName(i - 1))
		request, limit := got.Domain.Resources.Requests[key], got.Domain.Resources.Limits[key]
		if request.CmpInt64(1) != 0 || limit.CmpInt64(1) != 0 {
			return false
		}
		n, d := got.Networks[i], got.Domain.Devices.Interfaces[i]
		if n.Multus == nil || n.Multus.NetworkName != portName(i-1) || n.Name != n.Multus.NetworkName || d.Name != n.Name || d.SRIOV == nil || d.MacAddress != want.Domain.Devices.Interfaces[i].MacAddress {
			return false
		}
	}
	return true
}
