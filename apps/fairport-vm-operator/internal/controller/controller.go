package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	core "k8s.io/api/core/v1"
	storage "k8s.io/api/storage/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

type Reconciler struct {
	client.Client
	Namespace, Image string
	Discovery        bool
}
type run struct {
	*Reconciler
	ctx         context.Context
	v           *api.FairportVM
	s           *api.FairportVMStatus
	p           plan
	diskGID     *int64
	requestGiB  int64
	gpuSelector string
	internet    bool
	amd         bool
}

var pending = errors.New("waiting for dependencies")

func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	v := &api.FairportVM{}
	if err := r.Get(ctx, req.NamespacedName, v); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !controllerutil.ContainsFinalizer(v, finalizer) {
		if v.DeletionTimestamp != nil {
			return ctrl.Result{}, nil
		}
		controllerutil.AddFinalizer(v, finalizer)
		return ctrl.Result{}, r.Update(ctx, v)
	}
	before := v.DeepCopy()
	a := run{Reconciler: r, ctx: ctx, v: v, s: &v.Status}
	err := a.step()
	if !controllerutil.ContainsFinalizer(v, finalizer) {
		return ctrl.Result{}, err
	}
	status := m.ConditionFalse
	msg := v.Status.Phase
	delay := 30 * time.Second
	if err == nil && msg == "Running" {
		status = m.ConditionTrue
	}
	if errors.Is(err, pending) {
		delay = 3 * time.Second
	} else if err != nil {
		v.Status.Phase = "Blocked"
		msg = err.Error()
		ctrl.LoggerFrom(ctx).Error(err, "reconciliation blocked")
	}
	v.Status.ObservedGeneration = v.Generation
	meta.SetStatusCondition(&v.Status.Conditions, m.Condition{Type: "Ready", Status: status, Reason: v.Status.Phase, Message: msg, ObservedGeneration: v.Generation})
	if !reflect.DeepEqual(before.Status, v.Status) {
		if e := r.Status().Update(ctx, v); e != nil {
			return ctrl.Result{}, e
		}
	}
	return ctrl.Result{RequeueAfter: delay}, nil
}

func (a *run) metadata(ns, name string) m.ObjectMeta {
	return m.ObjectMeta{Name: name, Namespace: ns, Labels: map[string]string{owner: string(a.v.UID)}}
}
func (a *run) read(o client.Object) error {
	// Never merge expected labels into the server response.
	actual := reflect.New(reflect.TypeOf(o).Elem()).Interface().(client.Object)
	err := a.Get(a.ctx, client.ObjectKeyFromObject(o), actual)
	if err == nil {
		reflect.ValueOf(o).Elem().Set(reflect.ValueOf(actual).Elem())
	}
	if err == nil && o.GetLabels()[owner] != string(a.v.UID) {
		return fmt.Errorf("foreign %T %s", o, o.GetName())
	}
	return err
}
func (a *run) ensure(o client.Object) error {
	err := a.read(o)
	if kerr.IsNotFound(err) {
		if e := a.Create(a.ctx, o); e != nil {
			return e
		}
		return pending
	}
	if err == nil && o.GetDeletionTimestamp() != nil {
		return pending
	}
	return err
}
func (a *run) remove(o client.Object) error {
	err := a.read(o)
	if kerr.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, secret := o.(*core.Secret); secret && a.s.KeyUID != "" && string(o.GetUID()) != a.s.KeyUID {
		return fmt.Errorf("refusing to delete replaced disk key")
	}
	if o.GetDeletionTimestamp() == nil {
		if e := a.Delete(a.ctx, o, client.PropagationPolicy(m.DeletePropagationForeground), client.Preconditions{UID: ptr.To(o.GetUID())}); e != nil {
			return e
		}
	}
	return pending
}

func (a *run) reservation(name string) *core.ConfigMap {
	return &core.ConfigMap{ObjectMeta: a.metadata("kubevirt", "vm-"+name), Immutable: ptr.To(true), Data: map[string]string{"tenant": a.v.Namespace, "vm": a.v.Name}}
}
func (a *run) reserve() error {
	list := &core.NodeList{}
	if err := a.List(a.ctx, list, client.MatchingLabels(a.p.NodeSelector)); err != nil {
		return err
	}
	for i := range list.Items {
		n := &list.Items[i]
		ok, err := a.eligible(n)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		lock := a.reservation(n.Name)
		if err := a.Get(a.ctx, client.ObjectKeyFromObject(lock), lock); err == nil {
			continue
		} else if !kerr.IsNotFound(err) {
			return err
		}
		// Persist the chosen identity before taking the atomic reservation.
		a.s.NodeName = n.Name
		a.s.NodeUID = string(n.UID)
		return pending
	}
	return fmt.Errorf("no free qualified node")
}
func (a *run) step() error {
	v, s := a.v, a.s
	if v.DeletionTimestamp != nil {
		s.Phase = "Deleting"
		if err := a.ssh(false); err != nil {
			return err
		}
		if s.DiskID != "" {
			if err := a.destroy(); err != nil {
				return err
			}
			return pending
		}
		if s.NodeName != "" {
			lock := a.reservation(s.NodeName)
			err := a.Get(a.ctx, client.ObjectKeyFromObject(lock), lock)
			if err != nil && !kerr.IsNotFound(err) {
				return err
			}
			if err == nil && lock.Labels[owner] == string(v.UID) {
				return a.remove(lock)
			}
		}
		controllerutil.RemoveFinalizer(v, finalizer)
		return a.Update(a.ctx, v)
	}
	s.Phase = "Validating"
	if v.Namespace == a.Namespace || v.Namespace == "kubevirt" || v.Namespace == "kube-system" {
		return fmt.Errorf("reserved namespace")
	}
	t, p := &api.VMTenant{}, &api.VMProfile{}
	if err := a.Get(a.ctx, client.ObjectKey{Name: v.Namespace}, t); err != nil {
		return err
	}
	ready := meta.FindStatusCondition(t.Status.Conditions, "Ready")
	if t.DeletionTimestamp != nil || ready == nil || ready.Status != m.ConditionTrue || ready.ObservedGeneration != t.Generation {
		return fmt.Errorf("tenant is not ready")
	}
	ns := &core.Namespace{}
	if err := a.Get(a.ctx, client.ObjectKey{Name: v.Namespace}, ns); err != nil {
		return err
	}
	if ns.DeletionTimestamp != nil || t.Status.NamespaceUID != string(ns.UID) {
		return fmt.Errorf("tenant namespace identity changed")
	}
	if err := a.Get(a.ctx, client.ObjectKey{Name: v.Spec.Profile}, p); err != nil {
		return err
	}
	var size int64
	var err error
	a.p, size, err = resolve(v, p, t)
	if err != nil {
		return err
	}
	if t.Spec.RDMA {
		if err := a.loadRails(t); err != nil {
			return err
		}
	}
	secret := &core.Secret{}
	if err = a.Get(a.ctx, client.ObjectKey{Namespace: v.Namespace, Name: a.p.Secret}, secret); err != nil {
		return err
	}
	data := secret.Data["userdata"]
	valid := bytes.HasPrefix(data, []byte("#cloud-config")) || bytes.HasPrefix(data, []byte("#!")) || bytes.HasPrefix(data, []byte("Content-Type: multipart/"))
	if !valid || bytes.Contains(data, []byte("REPLACE_WITH_PUBLIC_KEY")) || !ptr.Deref(secret.Immutable, false) {
		return fmt.Errorf("require immutable bootstrap Secret with userdata")
	}
	class := &storage.StorageClass{}
	if err = a.Get(a.ctx, client.ObjectKey{Name: pool}, class); err != nil {
		return err
	}
	if class.Provisioner != "local.csi.openebs.io" || class.Parameters["storage"] != "lvm" || class.Parameters["volgroup"] != "fp_vm" || ptr.Deref(class.ReclaimPolicy, "") != "Delete" || !ptr.Deref(class.AllowVolumeExpansion, false) {
		return fmt.Errorf("unexpected VM storage class")
	}
	if s.DiskID == "" && ptr.Deref(class.VolumeBindingMode, "") != storage.VolumeBindingWaitForFirstConsumer {
		return fmt.Errorf("%s requires WaitForFirstConsumer for node-local storage", pool)
	}
	a.requestGiB = size
	a.gpuSelector = p.Annotations["compute.fairport.ai/gpu-selector"]
	s.Phase = "Scheduling"
	if s.NodeName == "" {
		return a.reserve()
	}
	node := &core.Node{}
	if err = a.Get(a.ctx, client.ObjectKey{Name: s.NodeName}, node); err != nil {
		return err
	}
	if node.Labels[prepared] != "" && node.Labels[enrollment] != "true" && string(node.UID) == s.NodeUID && s.DiskID != "" {
		if err := a.read(a.reservation(s.NodeName)); err != nil {
			return err
		}
		if v.Spec.RunStrategy == "Halted" && (s.DiskStage == "Active" || s.DiskStage == "Closing" || s.DiskStage == "Locked") {
			return a.storage()
		}
		s.Phase = "Draining"
		return nil
	}
	ok, err := a.eligible(node)
	if err != nil {
		return err
	}
	if string(node.UID) != s.NodeUID || !ok {
		return fmt.Errorf("reserved node changed or unavailable")
	}
	lock := a.reservation(s.NodeName)
	if s.DiskID == "" {
		err = a.ensure(lock)
		if err != nil {
			if lock.Labels[owner] != string(v.UID) || kerr.IsAlreadyExists(err) {
				s.NodeName = ""
				s.NodeUID = ""
			}
			return err
		}
	} else if err = a.read(lock); err != nil {
		return err
	}
	if a.p.LaunchProvider == "Auto" {
		a.p.LaunchProvider = launchProvider(node)
	}
	a.internet = t.Spec.InternetAccess
	a.amd = node.Labels["cpu-vendor.node.kubevirt.io/AMD"] == "true"
	if err = a.policy(t.Spec); err != nil {
		return err
	}
	if err = a.ssh(v.Spec.Access.SSH.Enabled); err != nil {
		return err
	}
	hash := a.p.hash(v.Spec.Profile + ":" + string(secret.UID))
	if s.DiskID == "" {
		existing := a.vm()
		if e := a.Get(a.ctx, client.ObjectKeyFromObject(existing), existing); e == nil {
			return fmt.Errorf("VM name already in use")
		} else if !kerr.IsNotFound(e) {
			return e
		}
		if e := a.noInstance(); e != nil {
			return e
		}
		s.HelperTolerations = a.p.Tolerations
		s.DiskID = string(uuid.NewUUID())
		s.DiskStage = "Key"
		s.ConfigurationHash = hash
		s.LastReimageGeneration = v.Spec.ReimageGeneration
		s.TargetGiB = size
		return pending
	}
	if v.Spec.ReimageGeneration < s.LastReimageGeneration {
		return fmt.Errorf("reimageGeneration cannot decrease")
	}
	if s.DiskStage == "Erasing" || s.DiskStage == "Wiped" || v.Spec.ReimageGeneration > s.LastReimageGeneration {
		s.Phase = "Reimaging"
		if v.Spec.RunStrategy != "Halted" {
			return fmt.Errorf("halt before reimaging")
		}
		if s.DiskStage != "Erasing" && s.DiskStage != "Wiped" {
			if s.DiskStage != "Locked" {
				return fmt.Errorf("wait for Stopped before reimaging")
			}
			s.DiskStage = "Erasing"
			return pending
		}
		return a.destroy()
	}
	if hash != s.ConfigurationHash {
		return fmt.Errorf("configuration changed, restore pinned profile or reimage a stopped VM")
	}
	if size < s.TargetGiB {
		return fmt.Errorf("disk shrinking is disabled")
	}
	if size > s.TargetGiB {
		if s.DiskStage != "Locked" || v.Spec.RunStrategy != "Halted" {
			return fmt.Errorf("wait for Stopped before growing")
		}
		s.TargetGiB = size
		s.DiskStage = "Growing"
		return pending
	}
	return a.storage()
}
