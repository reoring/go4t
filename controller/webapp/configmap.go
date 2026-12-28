package webapp

import (
	"crypto/sha256"
	"fmt"

	corev1 "k8s.io/api/core/v1"
)

const configKey = "app.conf"

// A digest is available only for an already observed, owned, current key.
// Neither a desired value nor a successful write is evidence of that state.
func projectConfigMap(t Target, cm *corev1.ConfigMap) (projection, string) {
	if cm == nil {
		return createChild(t, &corev1.ConfigMap{Data: map[string]string{configKey: t.Spec.Config}}), ""
	}
	p := existingChild(t, cm)
	if p.state != Current {
		return p, ""
	}
	if _, collision := cm.BinaryData[configKey]; collision {
		return projection{state: Blocked}, ""
	}
	p.setKey("/data", cm.Data, configKey, t.Spec.Config)
	if p.state == Drifted {
		if cm.Immutable != nil && *cm.Immutable {
			return projection{state: Blocked}, ""
		}
		return p, ""
	}
	return p, fmt.Sprintf("%x", sha256.Sum256([]byte(cm.Data[configKey])))
}
