package controller

import (
	"context"
	"testing"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	m "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestTenantIsolation(t *testing.T) {
	ctx := context.Background()
	ns := &core.Namespace{ObjectMeta: m.ObjectMeta{Name: "existing", UID: "original"}}
	r := TenantReconciler{Client: fake.NewClientBuilder().WithObjects(ns).Build(), Namespace: "ops", Release: "manager", ServiceAccount: "custom"}
	tenant := &api.VMTenant{ObjectMeta: m.ObjectMeta{UID: "first"}}
	for _, name := range []string{"default", "kube-system", "kubevirt", "ops", "bad.name", "existing"} {
		tenant.Name = name
		if r.enroll(ctx, tenant) == nil {
			t.Fatal("accepted", name)
		}
	}
	bindings := &rbac.RoleBindingList{}
	if err := r.List(ctx, bindings); err != nil || len(bindings.Items) != 0 {
		t.Fatal("granted access to unrelated namespace", err)
	}
	grant := &rbac.RoleBinding{ObjectMeta: m.ObjectMeta{Namespace: "existing", Name: "operator"},
		RoleRef:  rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: "ops-manager-tenant"},
		Subjects: []rbac.Subject{{Kind: "ServiceAccount", Name: "custom", Namespace: "ops"}}}
	if err := r.Create(ctx, grant); err != nil {
		t.Fatal(err)
	}
	if err := r.enroll(ctx, tenant); err != nil || tenant.Status.NamespaceUID != "original" {
		t.Fatal("legacy enrollment rejected", err)
	}
	if err := r.Get(ctx, client.ObjectKey{Name: "existing"}, ns); err != nil || ns.Labels[tenantOwner] != "" {
		t.Fatal("adopted external namespace", err)
	}
	grant.Subjects[0].Name = "foreign"
	if err := r.Update(ctx, grant); err != nil {
		t.Fatal(err)
	}
	if r.enroll(ctx, tenant) == nil {
		t.Fatal("accepted foreign subject")
	}
	tenant.Status.NamespaceUID = "replaced"
	if r.enroll(ctx, tenant) == nil {
		t.Fatal("accepted replaced namespace")
	}
}
