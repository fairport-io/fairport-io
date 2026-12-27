package controller

import (
	_ "embed"
	"fmt"
	apps "k8s.io/api/apps/v1"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

//go:embed disk.sh
var diskScript string

//go:embed import.sh
var importScript string

func (a *run) id() string { return "fp-" + a.s.DiskID }
func (a *run) pod(action string) core.PodTemplateSpec {
	id := a.id()
	limits := core.ResourceList{"cpu": resource.MustParse("2"), "memory": resource.MustParse("2Gi")}
	c := core.Container{Name: "disk", Image: a.Image, Command: []string{"bash", "-c", diskScript, "disk", action},
		Resources:     core.ResourceRequirements{Limits: limits},
		Env:           []core.EnvVar{{Name: "PV", Value: a.s.BackingPV}, {Name: "UUID", Value: a.s.DiskID}},
		VolumeDevices: []core.VolumeDevice{{Name: "disk", DevicePath: "/dev/target"}}}
	volumes := []core.Volume{{Name: "disk", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: id}}}}
	mount := func(name, path string, source core.VolumeSource, ro bool) {
		volumes = append(volumes, core.Volume{Name: name, VolumeSource: source})
		c.VolumeMounts = append(c.VolumeMounts, core.VolumeMount{Name: name, MountPath: path, ReadOnly: ro})
	}
	if action == "import" || action == "resize" {
		c.SecurityContext = &core.SecurityContext{RunAsUser: ptr.To(int64(107)), RunAsGroup: a.diskGID, RunAsNonRoot: ptr.To(true), AllowPrivilegeEscalation: ptr.To(false), Capabilities: &core.Capabilities{Drop: []core.Capability{"ALL"}}, SeccompProfile: &core.SeccompProfile{Type: core.SeccompProfileTypeRuntimeDefault}}
		if action == "import" {
			limits["memory"] = resource.MustParse("4Gi")
			c.Command[2] = importScript
			c.Env = []core.EnvVar{{Name: "URL", Value: a.p.Image}, {Name: "SHA256", Value: a.p.Checksum}, {Name: "GIB", Value: fmt.Sprint(a.s.TargetGiB)}}
			mount("work", "/work", core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{Medium: core.StorageMediumMemory, SizeLimit: ptr.To(resource.MustParse("1Gi"))}}, false)
		} else {
			c.Command = []string{"bash", "-ec", `for i in {1..120}; do if [[ $(blockdev --getsize64 /dev/target) == "$1" ]]; then exit 0; fi; sleep 2; done; exit 1`, "resize", fmt.Sprint((a.s.TargetGiB + 1) * gib)}
		}
	} else {
		c.SecurityContext = &core.SecurityContext{RunAsUser: ptr.To(int64(0)), Privileged: ptr.To(true)}
		mount("dev", "/dev", core.VolumeSource{HostPath: &core.HostPathVolumeSource{Path: "/dev", Type: ptr.To(core.HostPathDirectory)}}, false)
		if action == "format" || action == "open" || action == "erase" {
			mount("key", "/key", core.VolumeSource{Secret: &core.SecretVolumeSource{SecretName: id, DefaultMode: ptr.To(int32(0400))}}, true)
		}
	}
	spec := core.PodSpec{NodeSelector: map[string]string{hostLabel: a.s.NodeName}, Tolerations: a.p.Tolerations, AutomountServiceAccountToken: ptr.To(false), Volumes: volumes, RestartPolicy: core.RestartPolicyNever}
	if a.Discovery && (action == "close" || action == "wipe" || action == "erase") {
		// Releasing a reservation must remain possible during recovery.
		spec.Tolerations = append(spec.Tolerations, core.Toleration{Key: recoveryTaint, Operator: core.TolerationOpEqual, Value: "true", Effect: core.TaintEffectNoSchedule})
	}
	if action == "open" {
		spec.RestartPolicy = core.RestartPolicyAlways
		spec.TerminationGracePeriodSeconds = ptr.To(int64(3))
		c.Resources.Requests = core.ResourceList{"cpu": resource.MustParse("50m"), "memory": resource.MustParse("64Mi")}
		c.ReadinessProbe = &core.Probe{ProbeHandler: core.ProbeHandler{Exec: &core.ExecAction{Command: []string{"test", "-f", "/tmp/ready"}}}, PeriodSeconds: 2}
	}
	spec.Containers = []core.Container{c}
	return core.PodTemplateSpec{Spec: spec}
}

func (a *run) task(action string) *batch.Job {
	ns := a.Namespace
	if action == "import" {
		ns = a.v.Namespace
	}
	return &batch.Job{ObjectMeta: a.metadata(ns, action+"-"+a.id())}
}
func (a *run) job(action string) error {
	j := a.task(action)
	j.Spec = batch.JobSpec{Template: a.pod(action), BackoffLimit: ptr.To(int32(0))}
	if err := a.ensure(j); err != nil {
		return err
	}
	for _, c := range j.Status.Conditions {
		if c.Status != core.ConditionTrue {
			continue
		}
		if c.Type == batch.JobComplete {
			return nil
		}
		if c.Type == batch.JobFailed {
			return fmt.Errorf("inspect failed job %s/%s", j.Namespace, j.Name)
		}
	}
	return pending
}

func (a *run) opener() *apps.Deployment {
	return &apps.Deployment{ObjectMeta: a.metadata(a.Namespace, a.id())}
}
func (a *run) unlock() error {
	if err := a.remove(a.task("close")); err != nil {
		return err
	}
	d := a.opener()
	pod := a.pod("open")
	pod.Labels = map[string]string{"compute.fairport.ai/disk": a.s.DiskID}
	d.Spec = apps.DeploymentSpec{Replicas: ptr.To(int32(1)), Selector: &m.LabelSelector{MatchLabels: pod.Labels}, Template: pod, Strategy: apps.DeploymentStrategy{Type: apps.RecreateDeploymentStrategyType}}
	if err := a.ensure(d); err != nil {
		return err
	}
	if d.Status.ReadyReplicas != 1 || d.Status.ObservedGeneration < d.Generation {
		return pending
	}
	return nil
}
func (a *run) lock() error {
	if err := a.remove(a.opener()); err != nil {
		return err
	}
	return a.job("close")
}
