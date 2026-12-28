package webapp

import (
	"reflect"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Start with real creation payloads and supply the server/controller fields
// the fake client does not populate. TestChildrenCreateAndConverge checks the
// payloads independently of the drift and readiness predicates.
func projectionFixture(t *testing.T) (*corev1.ConfigMap, *appsv1.Deployment, *corev1.Service) {
	t.Helper()
	c := childAPI()
	for _, action := range []Action{SyncConfigMap, SyncDeployment, SyncService} {
		ch, _ := c.observe(t, projectionTarget())
		if err := ch.Apply(t.Context(), c, action); err != nil {
			t.Fatal(err)
		}
	}
	cm, d, svc := &corev1.ConfigMap{}, &appsv1.Deployment{}, &corev1.Service{}
	c.load(t, cm, d, svc)
	d.Generation = 3
	d.Status = appsv1.DeploymentStatus{ObservedGeneration: 3, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1}
	d.Spec.Template.Spec.Volumes[0].ConfigMap.DefaultMode = new(int32(0644))
	d.Spec.Template.Spec.Volumes[1].Secret.DefaultMode = new(int32(0440))
	d.Spec.Template.Spec.Containers[0].ImagePullPolicy = corev1.PullIfNotPresent
	svc.Spec.ClusterIP = "10.0.0.7"
	svc.Spec.ClusterIPs = []string{svc.Spec.ClusterIP}
	return cm, d, svc
}

func TestChildProjectionRepairPreservesSiblings(t *testing.T) {
	cm, d, svc := projectionFixture(t)
	cm.Data["notes"] = "unrelated to digest"
	cm.BinaryData = map[string][]byte{"other": {1, 2}}
	cm.Labels = map[string]string{"keep": "true"}
	template := &d.Spec.Template
	template.Labels["extra"] = "keep"
	template.Annotations["extra"] = "keep"
	pod := &template.Spec
	pod.Volumes[0].ConfigMap.Items = append([]corev1.KeyToPath{{Key: "notes", Path: "notes"}}, pod.Volumes[0].ConfigMap.Items...)
	pod.Volumes = append([]corev1.Volume{{Name: "scratch", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}, pod.Volumes...)
	pod.Containers = append([]corev1.Container{{Name: "sidecar", Image: "sidecar:1"}}, pod.Containers...)
	app := &pod.Containers[1]
	app.Env = []corev1.EnvVar{{Name: "EXTRA", Value: "keep"}}
	app.VolumeMounts = append([]corev1.VolumeMount{{Name: "scratch", MountPath: "/tmp"}}, app.VolumeMounts...)
	app.Ports = append([]corev1.ContainerPort{{Name: "metrics", ContainerPort: 9090}}, app.Ports...)
	svc.Spec.Ports = append([]corev1.ServicePort{{Name: "metrics", Port: 9090}}, svc.Spec.Ports...)
	svc.Spec.Ports[1].AppProtocol = new("example.org/cache")
	svc.Spec.Ports[1].NodePort = 31234
	for _, missing := range []bool{false, true} {
		stale, deployment, service := cm.DeepCopy(), d.DeepCopy(), svc.DeepCopy()
		delete(stale.Data, "app.conf")
		tpl := &deployment.Spec.Template
		delete(tpl.Labels, "go4t.dev/owner")
		tpl.Annotations["go4t.dev/config-digest"] = "old"
		deployment.Spec.Replicas = new(int32(4))
		a := &tpl.Spec.Containers[1]
		a.Image = "old"
		if missing {
			tpl.Spec.Volumes = tpl.Spec.Volumes[:1]
			a.VolumeMounts = a.VolumeMounts[:1]
			a.Ports = a.Ports[:1]
			service.Spec.Ports = service.Spec.Ports[:1]
		} else {
			tpl.Spec.Volumes[1].ConfigMap.Name = "old"
			tpl.Spec.Volumes[1].ConfigMap.Items[1].Path = "old"
			tpl.Spec.Volumes[2].Secret.SecretName = "old"
			a.VolumeMounts[1].ReadOnly = false
			a.VolumeMounts[2].MountPath = "/elsewhere"
			a.Ports[1].ContainerPort++
			a.Ports[1].Protocol = corev1.ProtocolUDP
			service.Spec.Ports[1].Port++
			service.Spec.Ports[1].TargetPort = intstr.FromString("wrong")
		}
		c := childAPI(stale, deployment, service)
		for i, action := range []Action{SyncConfigMap, SyncDeployment, SyncService} {
			ch, f := c.observe(t, projectionTarget())
			if f.Available || [3]Child{f.ConfigMap, f.Deployment, f.Service}[i] != Drifted {
				t.Fatalf("before action %d: %+v", action, f)
			}
			if i == 0 && ch.Apply(t.Context(), c, SyncDeployment) == nil {
				t.Fatal("attempted a rollout despite stale observed config")
			}
			if err := ch.Apply(t.Context(), c, action); err != nil || c.patches != i+1 || c.creates != 0 {
				t.Fatalf("action %d: err=%v patches=%d creates=%d", action, err, c.patches, c.creates)
			}
		}
		_, f := c.observe(t, projectionTarget())
		if !f.Available {
			t.Fatalf("did not converge: %+v", f)
		}
		wantD, wantS := d.DeepCopy(), svc.DeepCopy()
		if missing {
			// Missing entries cannot inherit per-entry settings from a previous owner.
			wantD.Spec.Template.Spec.Volumes[1].ConfigMap.DefaultMode = nil
			wantD.Spec.Template.Spec.Volumes[1].ConfigMap.Items = wantD.Spec.Template.Spec.Volumes[1].ConfigMap.Items[1:]
			wantD.Spec.Template.Spec.Volumes[2].Secret.DefaultMode = nil
			wantS.Spec.Ports[1].AppProtocol = nil
			wantS.Spec.Ports[1].NodePort = 0
		}
		gotC, gotD, gotS := &corev1.ConfigMap{}, &appsv1.Deployment{}, &corev1.Service{}
		c.load(t, gotC, gotD, gotS)
		for _, pair := range []struct{ got, want client.Object }{
			{gotC, cm.DeepCopy()}, {gotD, wantD}, {gotS, wantS},
		} {
			pair.want.SetResourceVersion(pair.got.GetResourceVersion())
			if !reflect.DeepEqual(pair.got, pair.want) {
				t.Fatalf("%T repair (missing=%v) changed unowned fields: got %+v want %+v", pair.got, missing, pair.got, pair.want)
			}
		}
	}
}

func TestChildBlockersPreventAllWrites(t *testing.T) {
	cm, d, svc := projectionFixture(t)
	for _, tc := range []struct {
		name   string
		obj    client.Object
		change func(client.Object)
		want   Child
	}{
		{"foreign UID", cm, func(o client.Object) { o.GetOwnerReferences()[0].UID = "earlier" }, Blocked},
		{"foreign name", d, func(o client.Object) { o.GetOwnerReferences()[0].Name = "different" }, Blocked},
		{"foreign group", svc, func(o client.Object) { o.GetOwnerReferences()[0].APIVersion = "other/v1" }, Blocked},
		{"foreign kind", cm, func(o client.Object) { o.GetOwnerReferences()[0].Kind = "Other" }, Blocked},
		{"not controller", svc, func(o client.Object) { o.GetOwnerReferences()[0].Controller = new(false) }, Blocked},
		{"unowned", d, func(o client.Object) { o.SetOwnerReferences(nil) }, Blocked},
		{"terminating", svc, func(o client.Object) {
			o.SetFinalizers([]string{"example.org/hold"})
			o.SetDeletionTimestamp(new(metav1.Now()))
		}, Terminating},
		{"immutable mismatch", cm, func(o client.Object) { m := o.(*corev1.ConfigMap); m.Immutable = new(true); m.Data = nil }, Blocked},
		{"binary key", cm, func(o client.Object) {
			m := o.(*corev1.ConfigMap)
			m.Data = nil
			m.BinaryData = map[string][]byte{"app.conf": {1}}
		}, Blocked},
		{"extra selector", d, func(o client.Object) { o.(*appsv1.Deployment).Spec.Selector.MatchLabels["extra"] = "yes" }, Blocked},
		{"selector expression", d, func(o client.Object) {
			o.(*appsv1.Deployment).Spec.Selector.MatchExpressions = []metav1.LabelSelectorRequirement{{Key: "env", Operator: metav1.LabelSelectorOpExists}}
		}, Blocked},
		{"occupied volume", d, func(o client.Object) {
			o.(*appsv1.Deployment).Spec.Template.Spec.Volumes[1].VolumeSource = corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}
		}, Blocked},
		{"occupied mount", d, func(o client.Object) {
			o.(*appsv1.Deployment).Spec.Template.Spec.Containers[0].VolumeMounts[0].Name = "other"
		}, Blocked},
		{"occupied app port", d, func(o client.Object) { o.(*appsv1.Deployment).Spec.Template.Spec.Containers[0].Ports[0].Name = "other" }, Blocked},
		{"service selector", svc, func(o client.Object) { o.(*corev1.Service).Spec.Selector["go4t.dev/owner"] = "other" }, Blocked},
		{"headless", svc, func(o client.Object) { o.(*corev1.Service).Spec.ClusterIP = corev1.ClusterIPNone }, Blocked},
		{"external", svc, func(o client.Object) { o.(*corev1.Service).Spec.Type = corev1.ServiceTypeLoadBalancer }, Blocked},
		{"occupied service port", svc, func(o client.Object) { o.(*corev1.Service).Spec.Ports[0].Name = "other" }, Blocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := tc.obj.DeepCopyObject().(client.Object)
			tc.change(obj)
			c := childAPI(obj)
			ch, f := c.observe(t, projectionTarget())
			got := map[client.Object]Child{cm: f.ConfigMap, d: f.Deployment, svc: f.Service}[tc.obj]
			if got != tc.want || f.Available {
				t.Fatalf("state %+v, want %d for %T", f, tc.want, obj)
			}
			for _, action := range []Action{SyncConfigMap, SyncDeployment, SyncService} {
				if err := ch.Apply(t.Context(), c, action); err == nil || c.patches+c.creates != 0 {
					t.Fatalf("action %d: err=%v patches=%d creates=%d", action, err, c.patches, c.creates)
				}
			}
		})
	}
}

func TestProjectionDefaultsAndRollout(t *testing.T) {
	cm, d, svc := projectionFixture(t)
	cm.Immutable = new(true)
	d.Spec.Replicas = nil
	d.Spec.Template.Spec.Containers[0].Ports[0].Protocol = ""
	svc.Spec.Type = ""
	svc.Spec.Ports[0].TargetPort = intstr.IntOrString{}
	svc.Spec.Ports[0].Protocol = ""
	c := childAPI(cm, d, svc)
	_, f := c.observe(t, projectionTarget())
	if !f.Available || f.ConfigMap != Current || f.Deployment != Current || f.Service != Current {
		t.Fatalf("defaulted projections were not quiet and ready: %+v", f)
	}
	for _, tc := range []struct {
		name   string
		change func(*appsv1.DeploymentStatus)
	}{
		{"older generation", func(s *appsv1.DeploymentStatus) { s.ObservedGeneration-- }},
		{"unrelated generation", func(s *appsv1.DeploymentStatus) { s.ObservedGeneration++ }},
		{"old replica", func(s *appsv1.DeploymentStatus) { s.Replicas++ }},
		{"not updated", func(s *appsv1.DeploymentStatus) { s.UpdatedReplicas-- }},
		{"not available", func(s *appsv1.DeploymentStatus) { s.AvailableReplicas-- }},
		{"still terminating", func(s *appsv1.DeploymentStatus) { s.TerminatingReplicas = new(int32(1)) }},
	} {
		stale := d.DeepCopy()
		tc.change(&stale.Status)
		if rolledOut(stale, 1) {
			t.Errorf("promoted rollout with %s: %+v", tc.name, stale.Status)
		}
	}
}
