package controller

import (
	"context"
	"reflect"
	"slices"
	"testing"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestFrontendPolicy(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec api.TenantSpec
	}{
		{"isolated", api.TenantSpec{}},
		{"internet", api.TenantSpec{InternetAccess: true}},
		{"site", api.TenantSpec{InternetAccess: true, ExcludedCIDRs: []string{"203.0.113.0/24"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := &api.FairportVM{}
			v.Namespace = "tenant"
			a := run{ctx: context.Background(), v: v, Reconciler: &Reconciler{Client: fake.NewClientBuilder().Build()}}
			get := func(name string) *unstructured.Unstructured {
				t.Helper()
				o := &unstructured.Unstructured{}
				o.SetAPIVersion("cilium.io/v2")
				o.SetKind("CiliumNetworkPolicy")
				if err := a.Get(a.ctx, client.ObjectKey{Namespace: v.Namespace, Name: name}, o); err != nil {
					t.Fatal(err)
				}
				return o
			}
			if err := a.policy(tc.spec); err != pending {
				t.Fatal(err)
			}
			guard := get("fairport-frontend-deny")
			if err := a.policy(tc.spec); err != pending {
				t.Fatal(err)
			}
			allow := get("fairport-frontend")
			egress, _, _ := unstructured.NestedSlice(allow.Object, "spec", "egress")
			deny, _, _ := unstructured.NestedSlice(guard.Object, "spec", "egressDeny")
			if tc.spec.InternetAccess {
				blocks := deny[0].(map[string]any)["toCIDR"].([]any)
				for _, cidr := range append([]string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16"}, tc.spec.ExcludedCIDRs...) {
					if !slices.Contains(blocks, any(cidr)) {
						t.Fatal("missing deny", cidr)
					}
				}
				deny = deny[1:]
				if len(egress) != 2 {
					t.Fatal(egress)
				}
			} else if len(egress) != 1 {
				t.Fatal(egress)
			}
			peers := deny[1].(map[string]any)["toEndpoints"].([]any)
			for i, pair := range [][2]string{{"k8s:io.kubernetes.pod.namespace", v.Namespace}, {"compute.fairport.ai/guest", "true"}} {
				terms := peers[i].(map[string]any)["matchExpressions"]
				if !reflect.DeepEqual(terms, []any{map[string]any{"key": pair[0], "operator": "NotIn", "values": []any{pair[1]}}}) {
					t.Fatal(terms)
				}
			}
			entities := deny[0].(map[string]any)["toEntities"].([]any)
			if slices.Contains(entities, any("world")) == tc.spec.InternetAccess {
				t.Fatal(entities)
			}
			for _, entity := range []string{"host", "remote-node", "kube-apiserver"} {
				if !slices.Contains(entities, any(entity)) {
					t.Fatal(entity)
				}
			}
			// Simulate upgrading an existing tenant without replacing its allow policy.
			if err := a.Delete(a.ctx, guard); err != nil {
				t.Fatal(err)
			}
			if err := a.policy(tc.spec); err != pending {
				t.Fatal(err)
			}
			if err := a.policy(tc.spec); err != nil {
				t.Fatal(err)
			}
			if get("fairport-frontend").GetResourceVersion() != allow.GetResourceVersion() {
				t.Fatal("allow policy changed")
			}
		})
	}
	for _, cidr := range []string{"invalid", "::/0", "10.0.0.1/8", "0.0.0.0/0"} {
		if err := (&run{}).policy(api.TenantSpec{InternetAccess: true, ExcludedCIDRs: []string{cidr}}); err == nil {
			t.Fatal(cidr)
		}
	}
}
