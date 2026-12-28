// Package ownedconfigmap reconciles one data key on a same-name ConfigMap.
package ownedconfigmap

import "sigs.k8s.io/controller-runtime/pkg/client"

type Child uint8

const (
	Missing Child = iota
	Foreign
	Terminating
	Drifted
	Current
)

type Action uint8

const (
	Noop Action = iota
	Create
	Blocked
	Wait
	PatchKey
)

// Binding connects a generated, checked decision to a concrete primary API.
// The Boolean input has domain-specific meaning; only Decide interprets it.
type Binding[T client.Object] struct {
	New     func() T
	Project func(T) (bool, string)
	DataKey string
	Decide  func(bool, Child) Action
}
