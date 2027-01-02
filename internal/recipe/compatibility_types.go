package recipe

import "github.com/reoring/go4t/internal/machinesynth"

// APIInput accompanies one side of a checked model comparison. Nil Objects
// means no snapshot was supplied, not a claim that the cluster is empty.
type APIInput struct {
	Binding []byte
	Objects []byte
}

// APIReport keeps the model-level verdict distinct from whether the same
// serialized objects retain their meaning under a generated API contract.
type APIReport struct {
	Version  int                      `json:"version"`
	Profile  string                   `json:"profile"`
	Model    *machinesynth.DiffReport `json:"model"`
	Before   APIContract              `json:"before"`
	After    APIContract              `json:"after"`
	Backward APIDirection             `json:"backward"`
	Rollback APIDirection             `json:"rollback"`
}

type APIContract struct {
	BindingSHA256 string            `json:"binding_sha256"`
	CRDSHA256     string            `json:"crd_sha256"`
	APIVersion    string            `json:"apiVersion"`
	Kind          string            `json:"kind"`
	Plural        string            `json:"plural"`
	Events        map[string]string `json:"events"`
	Phases        []string          `json:"phases,omitempty"`
	ConfigMap     *machineConfigMap `json:"configMap,omitempty"`
}

type APIDirection struct {
	Compatible bool         `json:"compatible"`
	Issues     []Issue      `json:"issues"`
	Stored     *StoredCheck `json:"stored,omitempty"`
}

type Issue struct {
	Reason string `json:"reason"`
	Field  string `json:"field"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	// A pointer distinguishes an empty initial witness from a schema change.
	History *string `json:"history,omitempty"`
}

type StoredCheck struct {
	SHA256       string          `json:"sha256"`
	Checked      int             `json:"checked"`
	Incompatible int             `json:"incompatible"`
	Findings     []ObjectFinding `json:"findings"`
}

type ObjectFinding struct {
	Namespace string  `json:"namespace"`
	Name      string  `json:"name"`
	Issues    []Issue `json:"issues"`
}

// A validated machine is indexed by persisted byte, not event ordinal.
type boundMachine struct {
	api     APIContract
	initial string
	codes   map[byte]string
	next    map[string]map[byte]string
}
