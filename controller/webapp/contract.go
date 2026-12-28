// Package webapp binds a checked WebApplication plan to Kubernetes effects.
package webapp

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Reference pins a name in the primary namespace to one instance.
type Reference struct {
	Name string
	UID  types.UID
}

type Spec struct {
	Suspended bool
	Database  Reference
	Secret    Reference
	Image     string
	Config    string
	Replicas  int32
	Port      int32
}

// Dependency and Child are classified observations, never transport errors.
type Dependency uint8

const (
	Unread Dependency = iota
	Missing
	Replaced
	Pending
	Ready
)

type Child uint8

const (
	Unseen Child = iota
	Absent
	Blocked
	Terminating
	Drifted
	Current
)

type Facts struct {
	Deleting, Valid, Suspended     bool
	Database, Secret               Dependency
	ConfigMap, Deployment, Service Child
	Available, StatusChanged       bool
}

type Action uint8

const (
	Noop Action = iota
	ReadDatabase
	ReadSecret
	ReadChildren
	Publish
	SyncConfigMap
	SyncDeployment
	SyncService
)

// Decision has no effect payload: the executor retains the observed identities.
// An empty Reason denotes an observation request or a deleting primary.
type Decision struct {
	Action Action
	Status metav1.ConditionStatus
	Reason string
}

type Binding[P, D client.Object] struct {
	NewPrimary         func() P
	NewDatabase        func() D
	Project            func(P) Spec
	Conditions         func(P) *[]metav1.Condition
	DatabaseConditions func(D) []metav1.Condition
	Decide             func(Facts) Decision
}

// Target binds the workload projection to the current primary, not to the
// name from a previous pass. Owner contains a controller reference.
type Target struct {
	Key   client.ObjectKey
	Owner metav1.OwnerReference
	Spec  Spec
}
