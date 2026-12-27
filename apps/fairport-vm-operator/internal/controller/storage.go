package controller

import (
	"crypto/rand"
	"fmt"

	core "k8s.io/api/core/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var rwo = []core.PersistentVolumeAccessMode{core.ReadWriteOnce}

func capacity(size int64) core.ResourceList {
	return core.ResourceList{"storage": *resource.NewQuantity(size*gib, resource.BinarySI)}
}

func (a *run) claim(raw bool) *core.PersistentVolumeClaim {
	ns, name, class, size := a.v.Namespace, a.id(), "", a.s.TargetGiB
	if raw {
		ns, name, class, size = a.Namespace, "", pool, size+1
	}
	c := &core.PersistentVolumeClaim{ObjectMeta: a.metadata(ns, a.id()), Spec: core.PersistentVolumeClaimSpec{
		VolumeName: name, VolumeMode: ptr.To(core.PersistentVolumeBlock), StorageClassName: &class,
		AccessModes: rwo, Resources: core.VolumeResourceRequirements{Requests: capacity(size)}}}
	if raw {
		c.Annotations = map[string]string{"volume.kubernetes.io/selected-node": a.s.NodeName}
	}
	return c
}

func (a *run) backing(c *core.PersistentVolumeClaim) error {
	if err := a.read(c); err != nil {
		return err
	}
	if c.Status.Phase != core.ClaimBound {
		return pending
	}
	pv := "pvc-" + string(c.UID)
	if c.Spec.VolumeName != pv || ptr.Deref(c.Spec.StorageClassName, "") != pool || ptr.Deref(c.Spec.VolumeMode, "") != core.PersistentVolumeBlock ||
		(a.s.BackingPV != "" && a.s.BackingPV != pv) {
		return fmt.Errorf("unexpected backing claim")
	}
	vol := &core.PersistentVolume{}
	if err := a.Get(a.ctx, client.ObjectKey{Name: pv}, vol); err != nil {
		return err
	}
	if vol.Spec.ClaimRef == nil || vol.Spec.ClaimRef.UID != c.UID || vol.Spec.CSI == nil || vol.Spec.CSI.Driver != "local.csi.openebs.io" || vol.Spec.CSI.VolumeHandle != pv {
		return fmt.Errorf("unexpected backing PV")
	}
	a.s.BackingPV = pv
	return nil
}
func (a *run) guestPV() *core.PersistentVolume {
	return &core.PersistentVolume{ObjectMeta: a.metadata("", a.id())}
}
func (a *run) expose(create bool) error {
	check := a.read
	if create {
		check = a.ensure
	}
	c := a.claim(false)
	if err := check(c); err != nil {
		return err
	}
	if c.Spec.VolumeName != a.id() || ptr.Deref(c.Spec.VolumeMode, "") != core.PersistentVolumeBlock {
		return fmt.Errorf("unexpected guest claim")
	}
	pv := a.guestPV()
	path := "/dev/mapper/" + a.id()
	pv.Spec = core.PersistentVolumeSpec{
		Capacity: capacity(a.s.TargetGiB), VolumeMode: ptr.To(core.PersistentVolumeBlock), AccessModes: rwo,
		PersistentVolumeReclaimPolicy: core.PersistentVolumeReclaimRetain,
		ClaimRef:                      &core.ObjectReference{Name: c.Name, Namespace: c.Namespace, UID: c.UID},
		PersistentVolumeSource:        core.PersistentVolumeSource{Local: &core.LocalVolumeSource{Path: path}},
		NodeAffinity:                  &core.VolumeNodeAffinity{Required: &core.NodeSelector{NodeSelectorTerms: []core.NodeSelectorTerm{{MatchExpressions: []core.NodeSelectorRequirement{{Key: hostLabel, Operator: core.NodeSelectorOpIn, Values: []string{a.s.NodeName}}}}}}},
	}
	if err := check(pv); err != nil {
		return err
	}
	if pv.Spec.Local == nil || pv.Spec.Local.Path != path || pv.Spec.ClaimRef == nil || pv.Spec.ClaimRef.UID != c.UID || pv.Spec.PersistentVolumeReclaimPolicy != "Retain" {
		return fmt.Errorf("unexpected guest PV")
	}
	if c.Status.Phase != core.ClaimBound {
		return pending
	}
	return nil
}
func (a *run) unexpose() error {
	if err := a.remove(a.claim(false)); err != nil {
		return err
	}
	return a.remove(a.guestPV())
}
func (a *run) key() *core.Secret { return &core.Secret{ObjectMeta: a.metadata(a.Namespace, a.id())} }
func (a *run) storage() error {
	s := a.s
	s.Phase = "ProvisioningStorage"
	key := a.key()
	err := a.read(key)
	if kerr.IsNotFound(err) && s.DiskStage == "Key" && s.KeyUID == "" {
		data := make([]byte, 32)
		if _, err = rand.Read(data); err != nil {
			return err
		}
		key.Immutable = ptr.To(true)
		key.Data = map[string][]byte{"passphrase": data}
		err = a.Create(a.ctx, key)
	}
	if err != nil {
		return err
	}
	if !ptr.Deref(key.Immutable, false) || len(key.Data["passphrase"]) != 32 || (s.KeyUID != "" && s.KeyUID != string(key.UID)) {
		return fmt.Errorf("invalid or replaced disk key")
	}
	if s.DiskStage == "Key" {
		s.KeyUID = string(key.UID)
		s.DiskStage = "Claim"
		return pending
	}
	c := a.claim(true)
	if s.DiskStage == "Claim" {
		if err = a.ensure(c); err != nil {
			return err
		}
	}
	if err = a.backing(c); err != nil {
		return err
	}
	switch s.DiskStage {
	case "Claim":
		s.DiskStage = "Format"
	case "Format":
		if err = a.job("format"); err != nil {
			return err
		}
		s.DiskStage = "Import"
	case "Import":
		s.Phase = "ImportingImage"
		if err = a.unlock(); err != nil {
			return err
		}
		if err = a.expose(true); err != nil {
			return err
		}
		if err = a.job("import"); err != nil {
			return err
		}
		s.CapacityGiB = s.TargetGiB
		s.DiskStage = "Closing"
	case "Closing":
		s.Phase = "Stopping"
		if err = a.remove(a.task("import")); err != nil {
			return err
		}
		if err = a.remove(a.task("format")); err != nil {
			return err
		}
		if err = a.lock(); err != nil {
			return err
		}
		s.DiskStage = "Locked"
	case "Growing":
		s.Phase = "Resizing"
		target := (s.TargetGiB + 1) * gib
		if c.Spec.Resources.Requests.Storage().Value() < target {
			c.Spec.Resources.Requests = capacity(s.TargetGiB + 1)
			if err = a.Update(a.ctx, c); err != nil {
				return err
			}
			return pending
		}
		if err = a.job("resize"); err != nil {
			return err
		}
		if c.Status.Capacity.Storage().Value() != target {
			return pending
		}
		s.DiskStage = "Rebind"
	case "Rebind":
		if err = a.remove(a.task("resize")); err != nil {
			return err
		}
		if err = a.unexpose(); err != nil {
			return err
		}
		s.DiskStage = "Expose"
	case "Expose":
		if err = a.expose(true); err != nil {
			return err
		}
		s.CapacityGiB = s.TargetGiB
		s.DiskStage = "Locked"
	case "Locked", "Active":
		if err = a.expose(false); err != nil {
			return err
		}
		if a.v.Spec.RunStrategy == "Halted" {
			s.Phase = "Stopping"
			if err = a.machine(false); err != nil {
				return err
			}
			if s.DiskStage == "Active" {
				s.DiskStage = "Closing"
				return pending
			}
			s.Phase = "Stopped"
			return nil
		}
		s.Phase = "Starting"
		if s.DiskStage == "Locked" {
			s.DiskStage = "Active"
			return pending
		}
		if err = a.unlock(); err != nil {
			return err
		}
		if err = a.machine(true); err != nil {
			return err
		}
		s.Phase = "Running"
		return nil
	default:
		return fmt.Errorf("unknown disk state")
	}
	return pending
}

// Persist wipe completion before releasing the CSI claim. Never regenerate a lost key.
func (a *run) destroy() error {
	s := a.s
	a.p.Tolerations = s.HelperTolerations
	n := &core.Node{}
	if err := a.Get(a.ctx, client.ObjectKey{Name: s.NodeName}, n); err != nil {
		return err
	}
	if string(n.UID) != s.NodeUID {
		return fmt.Errorf("node identity changed, quarantine disk")
	}
	if err := a.read(a.reservation(s.NodeName)); err != nil {
		return err
	}
	if err := a.remove(a.vm()); err != nil {
		return err
	}
	if err := a.noInstance(); err != nil {
		return err
	}
	for _, op := range []string{"import", "resize", "format"} {
		if err := a.remove(a.task(op)); err != nil {
			return err
		}
	}
	raw := a.claim(true)
	if s.DiskStage != "Wiped" {
		if s.BackingPV == "" {
			err := a.read(raw)
			if kerr.IsNotFound(err) {
				s.DiskStage = "Wiped"
				return pending
			}
			if err != nil {
				return err
			}
			if raw.Spec.VolumeName == "" && raw.Status.Phase == core.ClaimPending {
				return a.remove(raw)
			}
			if err = a.backing(raw); err != nil {
				return err
			}
			return pending
		}
		if err := a.backing(raw); err != nil {
			return err
		}
		if err := a.lock(); err != nil {
			return err
		}
		if err := a.unexpose(); err != nil {
			return err
		}
		action, method := "wipe", "luks2-overwrite-verify"
		// An upgrade must finish an existing full wipe, never race it.
		if err := a.read(a.task("wipe")); kerr.IsNotFound(err) {
			if s.CapacityGiB > 0 {
				key := a.key()
				if err := a.read(key); err != nil {
					return err
				}
				if s.KeyUID == "" || s.KeyUID != string(key.UID) || !ptr.Deref(key.Immutable, false) || len(key.Data["passphrase"]) != 32 || key.DeletionTimestamp != nil {
					return fmt.Errorf("invalid or replaced disk key")
				}
				action, method = "erase", "luks2-header-erase-verify"
			}
		} else if err != nil {
			return err
		}
		if err := a.job(action); err != nil {
			return err
		}
		if err := a.recordWipe(n, raw, method); err != nil {
			return err
		}
		s.DiskStage = "Wiped"
		return pending
	}
	for _, op := range []string{"close", "wipe", "erase"} {
		if err := a.remove(a.task(op)); err != nil {
			return err
		}
	}
	if err := a.remove(a.key()); err != nil {
		return err
	}
	if err := a.remove(raw); err != nil {
		return err
	}
	if s.BackingPV != "" {
		err := a.Get(a.ctx, client.ObjectKey{Name: s.BackingPV}, &core.PersistentVolume{})
		if err == nil {
			return pending
		}
		if !kerr.IsNotFound(err) {
			return err
		}
	}
	s.DiskID = ""
	s.BackingPV = ""
	s.KeyUID = ""
	s.DiskStage = ""
	s.CapacityGiB = 0
	return pending
}
