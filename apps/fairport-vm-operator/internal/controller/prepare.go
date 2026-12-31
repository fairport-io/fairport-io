package controller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	"github.com/fairport-io/fairport-io/apps/fairport-vm-operator/internal/discovery"
	apps "k8s.io/api/apps/v1"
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
const protected = "fairport.ai.node-restriction.kubernetes.io/"
const enrollment = protected + "vm-host"
const releaseData = protected + "release-data"

var lvUUID = regexp.MustCompile("^[a-zA-Z0-9]{6}(-[a-zA-Z0-9]{4}){5}-[a-zA-Z0-9]{6}$")

const recoveryTaint = protected + "recovering"
const hardware = protected + "hardware"
const prepared = protected + "prepared"
const diskGroup = protected + "disk-group"

func preparationID(n *core.Node) string {
	digest := sha256.Sum256([]byte(string(n.UID) + "/" + n.Status.NodeInfo.BootID))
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

func (r *HostReconciler) reservation(ctx context.Context, n *core.Node) (*api.FairportVM, error) {
	lock := &core.ConfigMap{}
	err := r.Get(ctx, client.ObjectKey{Namespace: "kubevirt", Name: "vm-" + n.Name}, lock)
	if kerr.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v := &api.FairportVM{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: lock.Data["tenant"], Name: lock.Data["vm"]}, v); err != nil {
		return nil, err
	}
	if !ptr.Deref(lock.Immutable, false) || v.UID == "" || string(v.UID) != lock.Labels[owner] || v.Status.NodeName != n.Name || v.Status.NodeUID != string(n.UID) || v.DeletionTimestamp != nil {
		return nil, fmt.Errorf("unverified worker reservation")
	}
	return v, nil
}

type idleCheck int

const (
	removingDRAConsumers idleCheck = iota
	excludingDrivers
	preparingGPU
)

func (r *HostReconciler) idle(ctx context.Context, n *core.Node, reserved *api.FairportVM, check idleCheck) error {
	if !n.Spec.Unschedulable && !recovering(n) {
		return fmt.Errorf("cordon and drain the worker first")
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
		if reserved != nil && reserved.Status.DiskID != "" && p.Namespace == r.Namespace && p.Labels["compute.fairport.ai/disk"] == reserved.Status.DiskID && parent != nil && parent.Kind == "ReplicaSet" {
			rs := &apps.ReplicaSet{}
			if err := r.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: parent.Name}, rs); err != nil {
				return err
			}
			deployment := &apps.Deployment{}
			if err := r.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: "fp-" + reserved.Status.DiskID}, deployment); err != nil {
				return err
			}
			if m.IsControlledBy(p, rs) && m.IsControlledBy(rs, deployment) && deployment.Labels[owner] == string(reserved.UID) {
				continue
			}
			return fmt.Errorf("unverified disk helper")
		}
		if check == removingDRAConsumers && parent != nil && parent.Kind == "DaemonSet" && parent.APIVersion == "apps/v1" &&
			(parent.Name == "nvidia-dcgm-exporter-dra" || parent.Name == "nvidia-dcgm-dra" || parent.Name == "nvidia-dra-validator") {
			continue
		}
		if check == preparingGPU && parent != nil && parent.Kind == "DaemonSet" && gpuOperand(parent.Name) {
			return fmt.Errorf("waiting for accelerator daemon %s", parent.Name)
		}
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

func gpuOperand(name string) bool {
	for _, part := range []string{"nvidia-driver", "nvidia-device-plugin", "nvidia-dra", "nvidia-container-toolkit", "nvidia-dcgm", "nvidia-operator-validator", "gpu-feature-discovery", "nvidia-vfio", "nvidia-vgpu", "nvidia-mig", "nvidia-fabricmanager", "nvidia-vm"} {
		if strings.Contains(name, part) {
			return true
		}
	}
	return false
}

func ourTaint(t core.Taint) bool {
	return t.Key == recoveryTaint && t.Value == "true" && t.Effect == core.TaintEffectNoSchedule
}
func recovering(n *core.Node) bool {
	return n.Labels[prepared] != "" && slices.ContainsFunc(n.Spec.Taints, ourTaint)
}

func fingerprint(devices []discovery.Device) string {
	hash := sha256.New()
	for _, d := range devices {
		fmt.Fprintf(hash, "%s/%s/%s;", d.Address, d.Selector, d.Role)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)[:16])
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
	deadline := int64(300)
	release := n.Labels[releaseData]
	if release != "" {
		selector[releaseData] = release
		c.Env = append(c.Env, core.EnvVar{Name: "RELEASE_DATA", Value: release})
		// Full write and readback of a multi-TiB burn-in LV.
		deadline = 24 * 60 * 60
	}
	return &batch.Job{ObjectMeta: m.ObjectMeta{Name: name, Namespace: r.Namespace, OwnerReferences: []m.OwnerReference{*ref}},
		Spec: batch.JobSpec{BackoffLimit: ptr.To(int32(0)), ActiveDeadlineSeconds: ptr.To(deadline), Template: core.PodTemplateSpec{Spec: core.PodSpec{
			// GPU handoff and storage release both use nsenter targeting host PID 1.
			HostPID: len(devices) > 0 || release != "", NodeSelector: selector, NodeName: n.Name, RestartPolicy: core.RestartPolicyNever, AutomountServiceAccountToken: ptr.To(false),
			Containers: []core.Container{c}, Volumes: []core.Volume{{Name: "host", VolumeSource: core.VolumeSource{HostPath: &core.HostPathVolumeSource{Path: "/", Type: ptr.To(core.HostPathDirectory)}}}},
		}}}}
}

func (r *HostReconciler) prepare(ctx context.Context, n *core.Node, s *api.HostStatus, k *kv.KubeVirt) (string, error) {
	if s.Reason == "InvalidInventory" || s.Reason == "UnverifiedVFIO" || !fresh(*s, time.Now()) || n.Status.NodeInfo.BootID == "" || n.Labels[hostLabel] != n.Name || n.Labels["kubernetes.io/os"] != "linux" {
		return "WaitingForWorker", nil
	}
	for _, key := range []string{"node-role.kubernetes.io/control-plane", "node-role.kubernetes.io/master", "node-role.kubernetes.io/etcd"} {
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
	if n.Labels["fairport.io/vm"] == "true" {
		return "LegacyBinderConflict", nil
	}
	if n.Labels[enrollment] != "true" {
		return "NotEnrolled", nil
	}
	reserved, err := r.reservation(ctx, n)
	if err != nil {
		return "ReservationConflict", err
	}
	release := n.Labels[releaseData]
	if release != "" && (!lvUUID.MatchString(release) || reserved != nil || n.Labels[prepared] != "" ||
		n.Labels[qualifiedLabel] != "" || !n.Spec.Unschedulable) {
		return "StorageReleaseBlocked", nil
	}
	if reserved != nil && n.Labels[prepared] == "" {
		return "DrainRequired", nil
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
	var profiles api.VMProfileList
	if err := r.List(ctx, &profiles); err != nil {
		return "ProfilesUnavailable", err
	}
	capacity, err := capacityGiB(ctx, r.Client, n.Name, reserved != nil)
	pendingPool := false
	if err != nil {
		total, dataErr := poolCapacity(ctx, r.Client, n.Name, "data", true)
		if dataErr == nil {
			if release == "" {
				return "WaitingForStorageRelease", nil
			}
			capacity, pendingPool, err = total, true, nil
		}
	}
	if err != nil {
		return "StorageUnavailable", err
	}
	poolName, add, reason := selectPool(n, profiles.Items, devices, existing, capacity, reserved)
	if reason != "" {
		return reason, nil
	}
	id := preparationID(n)
	done := n.Labels[prepared] == id
	if n.Labels[prepared] != "" {
		if n.Labels[hardware] != fingerprint(devices) {
			return "HardwareChanged", nil
		}
		if !done && !n.Spec.Unschedulable && !recovering(n) {
			if slices.ContainsFunc(n.Spec.Taints, func(t core.Taint) bool { return t.Key == recoveryTaint }) {
				return "TaintConflict", nil
			}
			before := n.DeepCopy()
			n.Spec.Taints = append(n.Spec.Taints, core.Taint{Key: recoveryTaint, Value: "true", Effect: core.TaintEffectNoSchedule})
			return "Recovering", r.Patch(ctx, n, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
		}
	}
	readyCheck := excludingDrivers
	if len(devices) > 0 {
		readyCheck = preparingGPU
		// Keep the DRA driver available until kubelet releases the monitoring claims.
		for _, check := range []idleCheck{removingDRAConsumers, excludingDrivers} {
			changes := exclusions()
			for key, value := range changes {
				consumer := strings.HasSuffix(key, "-dra") || strings.HasSuffix(key, ".dra-validator")
				if (check == removingDRAConsumers) != consumer || n.Labels[key] == value {
					delete(changes, key)
				}
			}
			if len(changes) == 0 {
				continue
			}
			if err := r.idle(ctx, n, reserved, check); err != nil {
				return "DrainRequired", err
			}
			before := n.DeepCopy()
			for key, value := range changes {
				n.Labels[key] = value
			}
			return "ExcludingGPUOperators", r.Patch(ctx, n, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
		}
	}

	job := &batch.Job{}
	if !done {
		err = r.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: id}, job)
		if kerr.IsNotFound(err) {
			if err := r.idle(ctx, n, reserved, readyCheck); err != nil {
				return "DrainRequired", err
			}
			return "PreparingWorker", r.Create(ctx, r.preparationJob(n, id, devices))
		}
		if err != nil {
			return "JobUnavailable", err
		}
		if !m.IsControlledBy(job, n) || job.Spec.Template.Spec.NodeName != n.Name || job.Status.Failed > 0 || job.Spec.Template.Spec.NodeSelector[releaseData] != release {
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
	if pendingPool {
		return "WaitingForStorageCapacity", nil
	}
	for _, d := range devices {
		if d.Driver != "vfio-pci" {
			return "VFIORequired", nil
		}
	}
	if len(add) > 0 {
		if err := r.idle(ctx, n, reserved, readyCheck); err != nil {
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
		if _, present := n.Labels[qualifiedLabel]; !present {
			before := n.DeepCopy()
			n.Labels[qualifiedLabel] = poolName
			return "RestoringQualification", r.Patch(ctx, n, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
		}
		if n.Labels[qualifiedLabel] != poolName {
			return "PoolConflict", nil
		}
		if n.Spec.Unschedulable {
			return "Prepared", nil
		}
		return "", nil
	}
	if err := r.idle(ctx, n, reserved, readyCheck); err != nil {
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
		delete(n.Labels, releaseData)
		n.Labels[prepared] = id
		n.Labels[hardware] = fingerprint(devices)
		n.Spec.Taints = slices.DeleteFunc(n.Spec.Taints, ourTaint)
		n.Labels[diskGroup] = term.Message
		n.Labels[qualifiedLabel] = poolName
		return "Prepared", r.Patch(ctx, n, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
	}
	return "MissingJobResult", nil
}

// Withdrawal removes placement authority only. A separate maintenance window
// owns driver restoration and shared KubeVirt permissions.
func (r *HostReconciler) withdraw(ctx context.Context, n *core.Node) (string, error) {
	job := &batch.Job{}
	err := r.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: preparationID(n)}, job)
	if err == nil && m.IsControlledBy(job, n) {
		if err := r.Delete(ctx, job, client.Preconditions{UID: &job.UID}, client.PropagationPolicy(m.DeletePropagationForeground)); err != nil {
			return "WithdrawalBlocked", err
		}
	} else if err != nil && !kerr.IsNotFound(err) {
		return "WithdrawalBlocked", err
	}
	if n.Labels[prepared] == "" {
		return "NotEnrolled", nil
	}
	lock := &core.ConfigMap{}
	err = r.Get(ctx, client.ObjectKey{Namespace: "kubevirt", Name: "vm-" + n.Name}, lock)
	if err == nil {
		return "Draining", nil
	}
	if !kerr.IsNotFound(err) {
		return "WithdrawalBlocked", err
	}
	before := n.DeepCopy()
	for _, key := range []string{prepared, qualifiedLabel, diskGroup, hardware} {
		delete(n.Labels, key)
	}
	n.Spec.Taints = slices.DeleteFunc(n.Spec.Taints, ourTaint)
	return "Retired", r.Patch(ctx, n, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}
