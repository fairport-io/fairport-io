package controller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	"github.com/fairport-io/fairport-io/apps/fairport-vm-operator/internal/discovery"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/utils/ptr"
	kv "kubevirt.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// NodeRestriction protects enrollment from kubelet self-authorization.
const protected = "fp.ai.node-restriction.kubernetes.io/"
const enrollment = protected + "vm-host"
const prepared = protected + "prepared"
const diskGroup = protected + "disk-group"

func preparationID(n *core.Node) string {
	digest := sha256.Sum256([]byte(string(n.UID) + "/" + n.Status.NodeInfo.BootID + "/" + n.Labels[enrollment]))
	return fmt.Sprintf("prepare-%x", digest[:16])
}

func exclusions() map[string]string {
	labels := map[string]string{}
	for _, part := range []string{"operands", "driver", "dcgm-dra", "dcgm-exporter-dra", "dra-driver", "dra-validator"} {
		labels["nvidia.com/gpu.deploy."+part] = "false"
	}
	return labels
}

func mappings(p *api.VMProfile, devices []discovery.Device, existing []kv.PciHostDevice) ([]kv.PciHostDevice, error) {
	resources, err := equal(p.Spec.Template.Spec.Domain.Resources)
	if err != nil {
		return nil, err
	}
	gpu := resources["gpu"]
	hw := p.Spec.Accelerators
	if hw == nil {
		if len(devices) != 0 || !gpu.IsZero() {
			return nil, fmt.Errorf("CPU profile requires CPU worker")
		}
		return nil, nil
	}
	counts := map[string]int64{}
	var add []kv.PciHostDevice
	for _, d := range devices {
		name := string(hw.GPUResource)
		if d.Role == "fabric" {
			name = string(hw.FabricResource)
		}
		if !pciSelector.MatchString(d.Selector) || !strings.Contains(name, "/") || len(validation.IsQualifiedName(name)) != 0 || hw.GPUResource == hw.FabricResource {
			return nil, fmt.Errorf("invalid accelerator mapping")
		}
		counts[d.Role]++
		found := false
		for _, set := range [][]kv.PciHostDevice{existing, add} {
			for _, old := range set {
				same := strings.EqualFold(old.PCIVendorSelector, d.Selector)
				if same != (old.ResourceName == name) || same && old.ExternalResourceProvider {
					return nil, fmt.Errorf("conflicting PCI resource %s", name)
				}
				found = found || same
			}
		}
		if !found {
			add = append(add, kv.PciHostDevice{PCIVendorSelector: d.Selector, ResourceName: name})
		}
	}
	if gpu.Value() < 1 || gpu.Value() != counts["gpu"] || int64(hw.FabricCount) != counts["fabric"] {
		return nil, fmt.Errorf("profile does not match whole worker")
	}
	return add, nil
}

func (r *HostReconciler) idle(ctx context.Context, n *core.Node) error {
	if !n.Spec.Unschedulable {
		return fmt.Errorf("cordon and drain the worker first")
	}
	err := r.Get(ctx, client.ObjectKey{Namespace: "kubevirt", Name: "vm-" + n.Name}, &core.ConfigMap{})
	if !kerr.IsNotFound(err) {
		return fmt.Errorf("cannot establish absence of reservation: %v", err)
	}
	var pods core.PodList
	if err := r.List(ctx, &pods, client.MatchingFields{"spec.nodeName": n.Name}); err != nil {
		return err
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.Status.Phase == core.PodSucceeded || p.Status.Phase == core.PodFailed {
			continue
		}
		parent := m.GetControllerOf(p)
		if parent == nil || parent.Kind != "DaemonSet" || parent.APIVersion != "apps/v1" || len(p.Spec.ResourceClaims) > 0 {
			return fmt.Errorf("worker has active workload %s/%s", p.Namespace, p.Name)
		}
		for _, c := range append(p.Spec.InitContainers, p.Spec.Containers...) {
			for _, resources := range []core.ResourceList{c.Resources.Requests, c.Resources.Limits} {
				for k := range resources {
					if strings.Contains(string(k), "/") {
						return fmt.Errorf("device consumer %s", p.Name)
					}
				}
			}
		}
	}
	return nil
}

func (r *HostReconciler) preparationJob(n *core.Node, name string, devices []discovery.Device) *batch.Job {
	selector := map[string]string{hostLabel: n.Name, enrollment: n.Labels[enrollment]}
	if len(devices) > 0 {
		for key, value := range exclusions() {
			selector[key] = value
		}
	}
	data, _ := json.Marshal(devices)
	ref := m.NewControllerRef(n, core.SchemeGroupVersion.WithKind("Node"))
	ref.BlockOwnerDeletion = nil
	c := core.Container{Name: "prepare", Image: r.Image, Args: []string{"prepare"},
		SecurityContext: &core.SecurityContext{RunAsUser: ptr.To(int64(0)), Privileged: ptr.To(true)},
		Env:             []core.EnvVar{{Name: "BOOT_ID", Value: n.Status.NodeInfo.BootID}, {Name: "DEVICES", Value: string(data)}, {Name: "APPARMOR_PROFILE", Value: r.AppArmor}},
		VolumeMounts:    []core.VolumeMount{{Name: "host", MountPath: "/host"}}}
	return &batch.Job{ObjectMeta: m.ObjectMeta{Name: name, Namespace: r.Namespace, OwnerReferences: []m.OwnerReference{*ref}},
		Spec: batch.JobSpec{BackoffLimit: ptr.To(int32(0)), ActiveDeadlineSeconds: ptr.To(int64(300)), Template: core.PodTemplateSpec{Spec: core.PodSpec{
			NodeSelector: selector, NodeName: n.Name, RestartPolicy: core.RestartPolicyNever, AutomountServiceAccountToken: ptr.To(false),
			Containers: []core.Container{c}, Volumes: []core.Volume{{Name: "host", VolumeSource: core.VolumeSource{HostPath: &core.HostPathVolumeSource{Path: "/", Type: ptr.To(core.HostPathDirectory)}}}},
		}}}}
}

func (r *HostReconciler) prepare(ctx context.Context, n *core.Node, s *api.HostStatus, k *kv.KubeVirt) (string, error) {
	if s.Reason == "InvalidInventory" || !fresh(*s, time.Now()) || n.Status.NodeInfo.BootID == "" || n.Labels[hostLabel] != n.Name || n.Labels["kubernetes.io/os"] != "linux" {
		return "WaitingForWorker", nil
	}
	for _, key := range []string{"node-role.kubernetes.io/control-plane", "node-role.kubernetes.io/master", "node-role.kubernetes.io/etcd", "fairport.io/vm"} {
		if _, ok := n.Labels[key]; ok {
			return "IneligibleWorker", nil
		}
	}
	ready := false
	for _, c := range n.Status.Conditions {
		if c.Type == core.NodeReady {
			ready = c.Status == core.ConditionTrue
		}
	}
	if !ready {
		return "NodeUnavailable", nil
	}
	profile := &api.VMProfile{}
	if err := r.Get(ctx, client.ObjectKey{Name: n.Labels[enrollment]}, profile); err != nil {
		return "ProfileUnavailable", err
	}
	poolName := profile.Spec.Template.Spec.NodeSelector[qualifiedLabel]
	if poolName == "" || len(validation.IsValidLabelValue(poolName)) != 0 || n.Labels[qualifiedLabel] != "" && n.Labels[qualifiedLabel] != poolName {
		return "PoolConflict", nil
	}
	for key, value := range profile.Spec.Template.Spec.NodeSelector {
		if key != qualifiedLabel {
			actual, ok := n.Labels[key]
			if !ok || actual != value {
				return "ProfileSelectorMismatch", nil
			}
		}
	}
	devices, err := discovery.Candidates(s.Inventory)
	if err != nil {
		return "UnsafeDevices", err
	}
	hd := k.Spec.Configuration.PermittedHostDevices
	var existing []kv.PciHostDevice
	if hd != nil {
		existing = hd.PciHostDevices
	}
	add, err := mappings(profile, devices, existing)
	if err != nil {
		return "DeviceMappingConflict", err
	}
	id := preparationID(n)
	labels := map[string]string{}
	if len(devices) > 0 {
		labels = exclusions()
	}
	for key, value := range labels {
		if n.Labels[key] != value {
			if err := r.idle(ctx, n); err != nil {
				return "DrainRequired", err
			}
			before := n.DeepCopy()
			for key, value := range labels {
				n.Labels[key] = value
			}
			return "ExcludingGPUOperators", r.Patch(ctx, n, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
		}
	}
	done := n.Labels[prepared] == id
	job := &batch.Job{}
	if !done {
		err = r.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: id}, job)
		if kerr.IsNotFound(err) {
			if err := r.idle(ctx, n); err != nil {
				return "DrainRequired", err
			}
			return "PreparingWorker", r.Create(ctx, r.preparationJob(n, id, devices))
		}
		if err != nil {
			return "JobUnavailable", err
		}
		if !m.IsControlledBy(job, n) || job.Spec.Template.Spec.NodeName != n.Name || job.Status.Failed > 0 {
			return "PreparationFailed", nil
		}
		for _, condition := range job.Status.Conditions {
			if condition.Type == batch.JobFailed && condition.Status == core.ConditionTrue {
				return "PreparationFailed", nil
			}
		}
		if job.Status.Succeeded != 1 || job.Status.CompletionTime == nil || s.ObservedAt.Before(job.Status.CompletionTime) {
			return "PreparingWorker", nil
		}
	}
	for _, d := range devices {
		if d.Driver != "vfio-pci" {
			return "VFIORequired", nil
		}
	}
	if len(add) > 0 {
		if err := r.idle(ctx, n); err != nil {
			return "DrainRequired", err
		}
		before := k.DeepCopy()
		if hd == nil {
			hd = &kv.PermittedHostDevices{}
			k.Spec.Configuration.PermittedHostDevices = hd
		}
		hd.PciHostDevices = append(hd.PciHostDevices, add...)
		return "RegisteringDevices", r.Patch(ctx, k, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
	}
	for _, a := range existing {
		var count int64
		for _, d := range devices {
			if strings.EqualFold(a.PCIVendorSelector, d.Selector) {
				count++
			}
		}
		q := n.Status.Allocatable[core.ResourceName(a.ResourceName)]
		if count > 0 && q.Value() != count {
			return "WaitingForDeviceCapacity", nil
		}
	}
	if done {
		if n.Labels[qualifiedLabel] != poolName {
			return "PoolConflict", nil
		}
		if n.Spec.Unschedulable {
			return "Prepared", nil
		}
		return "", nil
	}
	if err := r.idle(ctx, n); err != nil {
		return "DrainRequired", err
	}
	var pods core.PodList
	if err := r.List(ctx, &pods, client.InNamespace(r.Namespace), client.MatchingLabels{"batch.kubernetes.io/job-name": id}); err != nil {
		return "JobUnavailable", err
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		ref := m.GetControllerOf(pod)
		if !m.IsControlledBy(pod, job) || ref == nil || ref.Kind != "Job" || ref.Name != id || pod.Spec.NodeName != n.Name || pod.Status.Phase != core.PodSucceeded || len(pod.Status.ContainerStatuses) != 1 {
			continue
		}
		term := pod.Status.ContainerStatuses[0].State.Terminated
		if term == nil || term.ExitCode != 0 {
			continue
		}
		gid, err := strconv.ParseInt(term.Message, 10, 32)
		if err != nil || gid <= 0 {
			return "InvalidDiskGroup", nil
		}
		before := n.DeepCopy()
		n.Labels[prepared] = id
		n.Labels[diskGroup] = term.Message
		n.Labels[qualifiedLabel] = poolName
		return "Prepared", r.Patch(ctx, n, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
	}
	return "MissingJobResult", nil
}
