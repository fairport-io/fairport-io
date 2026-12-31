package main

import (
	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	"github.com/fairport-io/fairport-io/apps/fairport-vm-operator/internal/controller"
	"github.com/fairport-io/fairport-io/apps/fairport-vm-operator/internal/discovery"
	core "k8s.io/api/core/v1"
	extensions "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/typed/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgo "k8s.io/client-go/kubernetes/scheme"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	kv "kubevirt.io/api/core/v1"
	"os"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "prepare" {
		must(discovery.Prepare())
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "discover" {
		must(discovery.Run())
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "upgrade-crds" {
		crds := extensions.NewForConfigOrDie(ctrl.GetConfigOrDie()).CustomResourceDefinitions()
		must(upgradeCRDs(ctrl.SetupSignalHandler(), crds, os.DirFS("/crds")))
		return
	}
	ctrl.SetLogger(zap.New())
	s := runtime.NewScheme()
	api.AddToScheme(s)
	must(clientgo.AddToScheme(s))
	must(kv.AddToScheme(s))
	ns, image := os.Getenv("POD_NAMESPACE"), os.Getenv("HELPER_IMAGE")
	if ns == "" || image == "" {
		panic("require POD_NAMESPACE and HELPER_IMAGE")
	}
	cfg := ctrl.GetConfigOrDie()
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{Scheme: s, Metrics: metrics.Options{BindAddress: "0"}, LeaderElection: true, LeaderElectionID: "fairport-vm-operator.compute.fairport.ai", LeaderElectionNamespace: ns})
	must(err)
	// Direct reads avoid caching Secrets and observing stale deletion or volume state.
	c, err := client.New(cfg, client.Options{Scheme: s})
	must(err)
	r := &controller.Reconciler{Client: c, Namespace: ns, Image: image}
	if ds := os.Getenv("DISCOVERY_DAEMONSET"); ds != "" {
		profile := os.Getenv("WORKER_APPARMOR")
		if profile == "" {
			panic("discovery requires WORKER_APPARMOR")
		}
		r.Discovery = true
		k, err := coreclient.NewForConfig(cfg)
		must(err)
		must(ctrl.NewControllerManagedBy(mgr).For(&core.Node{}).Complete(&controller.HostReconciler{Client: c, Namespace: ns, DaemonSet: ds, Image: image, AppArmor: profile, Pods: k.Pods(ns)}))
	}
	tenant := &controller.TenantReconciler{Client: c, Namespace: ns, Release: os.Getenv("RELEASE_NAME"), ServiceAccount: os.Getenv("SERVICE_ACCOUNT"), VLANRange: os.Getenv("RDMA_VLAN_RANGE")}
	if tenant.Release == "" || tenant.ServiceAccount == "" {
		panic("require RELEASE_NAME and SERVICE_ACCOUNT")
	}
	must(ctrl.NewControllerManagedBy(mgr).For(&api.VMTenant{}).Complete(tenant))
	must(ctrl.NewControllerManagedBy(mgr).For(&api.FairportVM{}).Complete(r))
	must(mgr.Start(ctrl.SetupSignalHandler()))
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}
