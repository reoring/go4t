package webapp

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func tcp(protocol corev1.Protocol) bool {
	return protocol == "" || protocol == corev1.ProtocolTCP
}

func projectService(t Target, s *corev1.Service) projection {
	port := corev1.ServicePort{
		Name: portName, Protocol: corev1.ProtocolTCP,
		Port: t.Spec.Port, TargetPort: intstr.FromInt32(t.Spec.Port),
	}
	if s == nil {
		return createChild(t, &corev1.Service{Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, Selector: selector(t), Ports: []corev1.ServicePort{port},
		}})
	}
	p := existingChild(t, s)
	if p.state != Current {
		return p
	}
	spec := &s.Spec
	if !matchesSelector(spec.Selector, t) || (spec.Type != "" && spec.Type != corev1.ServiceTypeClusterIP) ||
		spec.ClusterIP == corev1.ClusterIPNone || spec.ExternalName != "" || len(spec.ExternalIPs) != 0 {
		return projection{state: Blocked}
	}
	// A different port cannot be renamed or displaced to make room for ours.
	index := -1
	for i := range spec.Ports {
		other := &spec.Ports[i]
		if other.Name == portName {
			if index >= 0 {
				return projection{state: Blocked}
			}
			index = i
		} else if other.Name == "" || (other.Port == port.Port && tcp(other.Protocol)) {
			return projection{state: Blocked}
		}
	}
	if index < 0 {
		p.appendItem("/spec/ports", len(spec.Ports), port)
		return p
	}
	got := &spec.Ports[index]
	path := listPath("/spec/ports", index)
	if !tcp(got.Protocol) {
		p.add(path+"/protocol", port.Protocol)
	}
	if got.Port != port.Port {
		p.add(path+"/port", port.Port)
	}
	target := got.TargetPort
	if target == (intstr.IntOrString{}) {
		target = intstr.FromInt32(got.Port)
	}
	if target != port.TargetPort {
		p.add(path+"/targetPort", port.TargetPort)
	}
	return p
}
