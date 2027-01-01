// Package history projects an append-only event history into one Kubernetes sink.
package history

import (
	owned "github.com/reoring/go4t/controller/ownedconfigmap"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Binding receives only generated, typed callbacks. A nil Child selects
// status.phase; otherwise the parent is read-only.
type Binding struct {
	New   func() *unstructured.Unstructured
	Phase func(string) (string, error)
	Child *ConfigMap
}

// ConfigMap delegates action selection to the checked OwnedConfigMap policy.
type ConfigMap struct {
	When, Key string
	Decide    func(bool, owned.Child) owned.Action
}
