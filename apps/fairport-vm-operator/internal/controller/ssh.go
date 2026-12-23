package controller

import (
	"fmt"
	"maps"

	core "k8s.io/api/core/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Publish only the guest launcher, never the worker or a raw storage helper.
func (a *run) ssh(enabled bool) error {
	name := "ssh-" + a.v.Name
	if len(validation.IsDNS1035Label(name)) > 0 {
		name = "ssh-" + string(a.v.UID)
	}
	svc := &core.Service{ObjectMeta: a.metadata(a.v.Namespace, name)}
	if !enabled {
		a.s.SSHHost = ""
		live := &core.Service{}
		err := a.Get(a.ctx, client.ObjectKeyFromObject(svc), live)
		if kerr.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if live.Labels[owner] != string(a.v.UID) {
			return nil
		}
		return a.remove(svc)
	}
	selector := map[string]string{owner: string(a.v.UID), "kubevirt.io": "virt-launcher"}
	svc.Spec = core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: selector, Ports: []core.ServicePort{{Name: "ssh", Protocol: core.ProtocolTCP, Port: 22, TargetPort: intstr.FromInt32(22)}}}
	if err := a.ensure(svc); err != nil {
		return err
	}
	spec := svc.Spec
	if spec.Type != core.ServiceTypeClusterIP || len(spec.ExternalIPs) > 0 || !maps.Equal(spec.Selector, selector) || len(spec.Ports) != 1 || spec.Ports[0].Port != 22 || spec.Ports[0].Protocol != core.ProtocolTCP || spec.Ports[0].TargetPort != intstr.FromInt32(22) {
		return fmt.Errorf("unexpected SSH service %s", name)
	}
	a.s.SSHHost = name + "." + svc.Namespace + ".svc"
	return nil
}
