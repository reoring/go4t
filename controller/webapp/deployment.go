package webapp

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	appName      = "app"
	configVolume = "config"
	secretVolume = "secret"
	podPath      = "/spec/template/spec"
)

func appPort(port int32) corev1.ContainerPort {
	return corev1.ContainerPort{Name: portName, Protocol: corev1.ProtocolTCP, ContainerPort: port}
}

func appMounts() []corev1.VolumeMount {
	return []corev1.VolumeMount{
		{Name: configVolume, MountPath: "/etc/go4t/config", ReadOnly: true},
		{Name: secretVolume, MountPath: "/etc/go4t/secret", ReadOnly: true},
	}
}

func appContainer(spec Spec) corev1.Container {
	return corev1.Container{
		Name: appName, Image: spec.Image,
		Ports: []corev1.ContainerPort{appPort(spec.Port)}, VolumeMounts: appMounts(),
	}
}

func configFile() corev1.KeyToPath {
	return corev1.KeyToPath{Key: configKey, Path: configKey}
}

func appVolume(t Target, name string) corev1.Volume {
	v := corev1.Volume{Name: name}
	if name == configVolume {
		v.ConfigMap = &corev1.ConfigMapVolumeSource{
			LocalObjectReference: corev1.LocalObjectReference{Name: t.Key.Name},
			Items:                []corev1.KeyToPath{configFile()},
		}
	} else {
		v.Secret = &corev1.SecretVolumeSource{SecretName: t.Spec.Secret.Name}
	}
	return v
}

func appVolumes(t Target) []corev1.Volume {
	return []corev1.Volume{appVolume(t, configVolume), appVolume(t, secretVolume)}
}

func projectDeployment(t Target, d *appsv1.Deployment, digest string) projection {
	if d == nil {
		if digest == "" {
			return projection{state: Absent}
		}
		return createChild(t, &appsv1.Deployment{Spec: appsv1.DeploymentSpec{
			Replicas: new(t.Spec.Replicas), Selector: &metav1.LabelSelector{MatchLabels: selector(t)},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: selector(t), Annotations: map[string]string{configDigest: digest}},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{appContainer(t.Spec)}, Volumes: appVolumes(t)},
			},
		}})
	}
	p := existingChild(t, d)
	if p.state != Current {
		return p
	}
	sel := d.Spec.Selector
	template := &d.Spec.Template
	if sel == nil || len(sel.MatchExpressions) != 0 || !matchesSelector(sel.MatchLabels, t) ||
		!p.projectVolumes(template.Spec.Volumes, t) || !p.projectApp(&template.Spec, t.Spec) {
		return projection{state: Blocked}
	}
	// Still detect incompatible occupants above while the config is pending,
	// but never prepare a rollout from the desired (unobserved) bytes.
	if digest == "" {
		return projection{state: Drifted}
	}
	replicas := int32(1)
	if d.Spec.Replicas != nil {
		replicas = *d.Spec.Replicas
	}
	if replicas != t.Spec.Replicas {
		p.add("/spec/replicas", t.Spec.Replicas)
	}
	p.setKey("/spec/template/metadata/labels", template.Labels, ownerLabel, string(t.Owner.UID))
	p.setKey("/spec/template/metadata/annotations", template.Annotations, configDigest, digest)
	return p
}

func (p *projection) projectVolumes(volumes []corev1.Volume, t Target) bool {
	const path = podPath + "/volumes"
	if len(volumes) == 0 {
		p.add(path, appVolumes(t))
		return true
	}
	for _, name := range [...]string{configVolume, secretVolume} {
		index := -1
		for j := range volumes {
			if volumes[j].Name == name {
				if index >= 0 {
					return false
				}
				index = j
			}
		}
		if index < 0 {
			p.appendItem(path, len(volumes), appVolume(t, name))
			continue
		}
		// A different source at a reserved name is not ours to replace.
		// In particular, don't reset defaultMode on a reference change.
		v := &volumes[index]
		base := listPath(path, index)
		if v.Name == configVolume {
			cm := v.ConfigMap
			if cm == nil || !p.projectConfigFile(base+"/configMap/items", cm.Items) {
				return false
			}
			if cm.Name != t.Key.Name {
				p.add(base+"/configMap/name", t.Key.Name)
			}
			if cm.Optional != nil && *cm.Optional {
				p.add(base+"/configMap/optional", false)
			}
		} else {
			if v.Secret == nil {
				return false
			}
			if v.Secret.SecretName != t.Spec.Secret.Name {
				p.add(base+"/secret/secretName", t.Spec.Secret.Name)
			}
			if v.Secret.Optional != nil && *v.Secret.Optional {
				p.add(base+"/secret/optional", false)
			}
		}
	}
	return true
}

func (p *projection) projectConfigFile(path string, files []corev1.KeyToPath) bool {
	index := -1
	for i := range files {
		if files[i].Key == configKey {
			if index >= 0 {
				return false
			}
			index = i
		} else if files[i].Path == configKey {
			return false
		}
	}
	if index < 0 {
		p.appendItem(path, len(files), configFile())
	} else if files[index].Path != configKey {
		p.add(listPath(path, index)+"/path", configKey)
	}
	return true
}

func (p *projection) projectApp(pod *corev1.PodSpec, spec Spec) bool {
	const path = podPath + "/containers"
	index := -1
	for i := range pod.Containers {
		c := &pod.Containers[i]
		if c.Name == appName {
			if index >= 0 {
				return false
			}
			index = i
		} else if !portsDisjoint(c.Ports, spec.Port) {
			return false
		}
	}
	for i := range pod.InitContainers {
		c := &pod.InitContainers[i]
		if c.Name == appName || !portsDisjoint(c.Ports, spec.Port) {
			return false
		}
	}
	if index < 0 {
		p.appendItem(path, len(pod.Containers), appContainer(spec))
		return true
	}
	app := &pod.Containers[index]
	base := listPath(path, index)
	if app.Image != spec.Image {
		p.add(base+"/image", spec.Image)
	}
	return p.projectPort(base+"/ports", app.Ports, spec.Port) && p.projectMounts(base+"/volumeMounts", app.VolumeMounts)
}

func portsDisjoint(ports []corev1.ContainerPort, port int32) bool {
	for i := range ports {
		if ports[i].Name == portName || (ports[i].ContainerPort == port && tcp(ports[i].Protocol)) {
			return false
		}
	}
	return true
}

func (p *projection) projectPort(path string, ports []corev1.ContainerPort, port int32) bool {
	index := -1
	for i := range ports {
		if ports[i].Name == portName {
			if index >= 0 {
				return false
			}
			index = i
		} else if ports[i].ContainerPort == port && tcp(ports[i].Protocol) {
			return false
		}
	}
	if index < 0 {
		p.appendItem(path, len(ports), appPort(port))
		return true
	}
	base := listPath(path, index)
	if ports[index].ContainerPort != port {
		p.add(base+"/containerPort", port)
	}
	if !tcp(ports[index].Protocol) {
		p.add(base+"/protocol", corev1.ProtocolTCP)
	}
	return true
}

func (p *projection) projectMounts(path string, mounts []corev1.VolumeMount) bool {
	want := appMounts()
	if len(mounts) == 0 {
		p.add(path, want)
		return true
	}
	for _, desired := range want {
		index := -1
		for i := range mounts {
			m := &mounts[i]
			if m.Name == desired.Name {
				if index >= 0 || m.SubPath != "" || m.SubPathExpr != "" {
					return false
				}
				index = i
			} else if m.MountPath == desired.MountPath {
				return false
			}
		}
		if index < 0 {
			p.appendItem(path, len(mounts), desired)
			continue
		}
		base := listPath(path, index)
		if mounts[index].MountPath != desired.MountPath {
			p.add(base+"/mountPath", desired.MountPath)
		}
		if !mounts[index].ReadOnly {
			p.add(base+"/readOnly", true)
		}
	}
	return true
}

func rolledOut(d *appsv1.Deployment, desired int32) bool {
	s := &d.Status
	return d.Generation > 0 && s.ObservedGeneration == d.Generation &&
		s.UpdatedReplicas == desired && s.AvailableReplicas == desired && s.Replicas == desired &&
		s.UnavailableReplicas == 0 && (s.TerminatingReplicas == nil || *s.TerminatingReplicas == 0)
}
