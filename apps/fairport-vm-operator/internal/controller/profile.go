package controller

import (
	"context"
	"fmt"
	"slices"
	"strings"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	"github.com/fairport-io/fairport-io/apps/fairport-vm-operator/internal/discovery"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
	kv "kubevirt.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func capacityGiB(ctx context.Context, c client.Client, node string, reserved bool) (int64, error) {
	return poolCapacity(ctx, c, node, "fp_vm", reserved)
}

func poolCapacity(ctx context.Context, c client.Client, node, pool string, total bool) (int64, error) {
	lvm := &unstructured.Unstructured{}
	lvm.SetAPIVersion("local.openebs.io/v1alpha1")
	lvm.SetKind("LVMNode")
	if err := c.Get(ctx, client.ObjectKey{Namespace: "openebs", Name: node}, lvm); err != nil {
		return 0, err
	}
	groups, _, err := unstructured.NestedSlice(lvm.Object, "volumeGroups")
	if err != nil {
		return 0, err
	}
	for _, raw := range groups {
		group, ok := raw.(map[string]any)
		if !ok || group["name"] != pool {
			continue
		}
		if missing, ok := group["missingPvCount"]; ok && missing != int64(0) {
			return 0, fmt.Errorf("incomplete volume group")
		}
		// An existing reservation may already own most of the pool.
		field := "free"
		if total {
			field = "size"
		}
		text, _ := group[field].(string)
		q, err := resource.ParseQuantity(text)
		if err != nil {
			return 0, err
		}
		return q.Value() / gib, nil
	}
	return 0, fmt.Errorf("%s unavailable", pool)
}

// Equivalent guest sizes can share a pool. Never break a hardware tie by list order.
func selectPool(n *core.Node, profiles []api.VMProfile, devices []discovery.Device, existing []kv.PciHostDevice, capacity int64, reservation *api.FairportVM) (string, []kv.PciHostDevice, string) {
	poolName := ""
	var add []kv.PciHostDevice
	for i := range profiles {
		profile := &profiles[i]
		if profile.DeletionTimestamp != nil || reservation != nil && profile.Name != reservation.Spec.Profile {
			continue
		}
		spec := profile.Spec.Template.Spec
		pool := spec.NodeSelector[qualifiedLabel]
		if pool == "" || len(validation.IsValidLabelValue(pool)) != 0 || n.Labels[qualifiedLabel] != "" && n.Labels[qualifiedLabel] != pool {
			continue
		}
		resources, err := equal(spec.Domain.Resources)
		if err != nil || resources.Cpu().Sign() <= 0 || resources.Memory().Sign() <= 0 {
			continue
		}
		disk, err := diskSize(spec.Storage.RootDisk.Size)
		if err != nil || disk+1 > capacity {
			continue
		}
		if profile.Spec.DedicatedCPUPlacement == nil || *profile.Spec.DedicatedCPUPlacement {
			if n.Labels["kubevirt.io/cpumanager"] != "true" {
				continue
			}
		}
		// Reuse the scheduling checks before PCI resources have been registered.
		candidate := n.DeepCopy()
		candidate.Labels[qualifiedLabel] = pool
		candidate.Spec.Unschedulable = false
		candidate.Spec.Taints = slices.DeleteFunc(candidate.Spec.Taints, func(t core.Taint) bool { return t.Key == core.TaintNodeUnschedulable || t.Key == recoveryTaint })
		delete(resources, "gpu")
		spec.Domain.Resources.Requests = resources
		if !matches(candidate, plan{TemplateSpec: spec}) {
			continue
		}
		// Optional exact identity for a new model with no KubeVirt mapping yet.
		selector := profile.Annotations["compute.fairport.ai/gpu-selector"]
		if selector != "" && !slices.ContainsFunc(devices, func(d discovery.Device) bool { return d.Role == "gpu" && strings.EqualFold(selector, d.Selector) }) {
			continue
		}
		extra, err := mappings(profile, devices, existing)
		if err != nil {
			continue
		}
		if poolName != "" && (poolName != pool || !slices.Equal(add, extra)) {
			return "", nil, "AmbiguousProfiles"
		}
		poolName, add = pool, extra
	}
	if poolName == "" {
		return "", nil, "NoCompatibleProfile"
	}
	return poolName, add, ""
}
