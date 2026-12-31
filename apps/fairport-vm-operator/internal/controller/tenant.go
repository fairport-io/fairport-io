package controller

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const tenantOwner = "compute.fairport.ai/tenant"

type TenantReconciler struct {
	client.Client
	Namespace, Release, ServiceAccount, VLANRange string
}

func (r *TenantReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	t := &api.VMTenant{}
	if err := r.Get(ctx, req.NamespacedName, t); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if t.DeletionTimestamp != nil {
		return r.retire(ctx, t)
	}
	if controllerutil.AddFinalizer(t, tenantOwner) {
		return ctrl.Result{}, r.Update(ctx, t)
	}
	previous := t.DeepCopy().Status
	condition := m.Condition{Type: "Ready", Status: m.ConditionTrue, Reason: "Enrolled", Message: "Tenant access is ready", ObservedGeneration: t.Generation}
	if err := r.enroll(ctx, t); err != nil {
		condition.Status, condition.Reason, condition.Message = m.ConditionFalse, "Blocked", err.Error()
	}
	if meta.SetStatusCondition(&t.Status.Conditions, condition) || !reflect.DeepEqual(previous, t.Status) {
		if err := r.Status().Update(ctx, t); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}

func (r *TenantReconciler) enroll(ctx context.Context, t *api.VMTenant) error {
	name := t.Name
	if len(validation.IsDNS1123Label(name)) != 0 || name == "default" || name == "kubevirt" || name == r.Namespace || strings.HasPrefix(name, "kube-") {
		return fmt.Errorf("invalid or reserved tenant namespace %q", name)
	}
	labels := map[string]string{tenantOwner: string(t.UID)}
	ns := &core.Namespace{}
	err := r.Get(ctx, client.ObjectKey{Name: name}, ns)
	if kerr.IsNotFound(err) && t.Status.NamespaceUID == "" {
		// No owner reference: deleting a tenant must never cascade to its namespace.
		ns.ObjectMeta = m.ObjectMeta{Name: name, Labels: labels}
		err = r.Create(ctx, ns)
	}
	if err != nil {
		return err
	}
	if ns.DeletionTimestamp != nil || (t.Status.NamespaceUID != "" && t.Status.NamespaceUID != string(ns.UID)) {
		return fmt.Errorf("tenant namespace terminating or replaced")
	}
	id := ns.Labels[tenantOwner]
	if id != "" && id != string(t.UID) {
		return fmt.Errorf("namespace belongs to another tenant UID")
	}
	role := rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: r.Namespace + "-" + r.Release + "-tenant"}
	sa := rbac.Subject{Kind: "ServiceAccount", Namespace: r.Namespace, Name: r.ServiceAccount}
	grant := &rbac.RoleBinding{}
	err = r.Get(ctx, client.ObjectKey{Namespace: name, Name: r.Release}, grant)
	if kerr.IsNotFound(err) && id == "" {
		// Existing manually enrolled namespaces may already grant this exact access.
		err = r.Get(ctx, client.ObjectKey{Namespace: name, Name: "operator"}, grant)
	}
	if kerr.IsNotFound(err) && id == string(t.UID) {
		grant = &rbac.RoleBinding{ObjectMeta: m.ObjectMeta{Namespace: name, Name: r.Release, Labels: labels}, RoleRef: role, Subjects: []rbac.Subject{sa}}
		err = r.Create(ctx, grant)
	}
	if err != nil {
		return fmt.Errorf("tenant access: %w", err)
	}
	if grant.DeletionTimestamp != nil || grant.Labels[tenantOwner] != id || grant.RoleRef != role || len(grant.Subjects) != 1 || grant.Subjects[0] != sa {
		return fmt.Errorf("conflicting tenant RoleBinding")
	}
	t.Status.NamespaceUID = string(ns.UID)
	if t.Spec.RDMA {
		if id != string(t.UID) {
			return fmt.Errorf("RDMA requires an operator-owned namespace")
		}
		return r.network(ctx, t)
	}
	if t.Status.Network != "" {
		return fmt.Errorf("remove the tenant to release its network")
	}
	return nil
}

func (r *TenantReconciler) retire(ctx context.Context, t *api.VMTenant) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(t, tenantOwner) {
		return ctrl.Result{}, nil
	}
	guests := &api.FairportVMList{}
	if err := r.List(ctx, guests, client.InNamespace(t.Name), client.Limit(1)); err != nil {
		return ctrl.Result{}, err
	}
	if len(guests.Items) > 0 {
		if meta.SetStatusCondition(&t.Status.Conditions, m.Condition{Type: "Ready", Status: m.ConditionFalse, Reason: "GuestsRemain", Message: "Waiting for VM cleanup", ObservedGeneration: t.Generation}) {
			if err := r.Status().Update(ctx, t); err != nil {
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	if t.Spec.RDMA || t.Status.Network != "" {
		if err := r.releaseNetwork(ctx, t); err == pending {
			return ctrl.Result{RequeueAfter: 3 * time.Second}, nil
		} else if err != nil {
			return ctrl.Result{}, err
		}
	}
	grant := &rbac.RoleBinding{}
	err := r.Get(ctx, client.ObjectKey{Namespace: t.Name, Name: r.Release}, grant)
	if err != nil && !kerr.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	if err == nil && grant.Labels[tenantOwner] == string(t.UID) {
		if err := r.Delete(ctx, grant, client.Preconditions{UID: &grant.UID, ResourceVersion: &grant.ResourceVersion}); err != nil {
			return ctrl.Result{}, err
		}
	}
	controllerutil.RemoveFinalizer(t, tenantOwner)
	return ctrl.Result{}, r.Update(ctx, t)
}
