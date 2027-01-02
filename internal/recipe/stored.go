package recipe

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/reoring/go4t/internal/contract"
)

// Keep Kubernetes metadata open, but accept only the generated spec and status.
// Pointers distinguish missing fields from a valid empty history or child value.
type storedObject struct {
	APIVersion string         `json:"apiVersion"`
	Kind       string         `json:"kind"`
	Metadata   map[string]any `json:"metadata"`
	Spec       *struct {
		Events *string `json:"events"`
		Value  *string `json:"value"`
	} `json:"spec"`
	Status *struct {
		Phase *string `json:"phase"`
	} `json:"status"`
}

const storedLabel = `[a-z0-9]([-a-z0-9]*[a-z0-9])?`

var (
	storedNamespace = regexp.MustCompile(`^` + storedLabel + `$`)
	storedName      = regexp.MustCompile(`^` + storedLabel + `(\.` + storedLabel + `)*$`)
)

func checkStored(data []byte, from, to *boundMachine, fixed []Issue) (*StoredCheck, error) {
	var snapshot struct {
		storedObject
		Items []storedObject `json:"items"`
	}
	if err := contract.DecodeStrict(data, &snapshot); err != nil {
		// Decoder errors may quote keys from private annotations or malformed values.
		return nil, errors.New("invalid or ambiguous stored object JSON")
	}
	items := snapshot.Items
	if items == nil {
		items = []storedObject{snapshot.storedObject}
	} else {
		generic := snapshot.APIVersion == "v1" && snapshot.Kind == "List"
		typed := snapshot.APIVersion == from.api.APIVersion && snapshot.Kind == from.api.Kind+"List"
		if (!generic && !typed) || snapshot.Spec != nil || snapshot.Status != nil {
			return nil, errors.New("expected a v1 List or matching source KindList")
		}
	}

	result := &StoredCheck{Checked: len(items), Findings: []ObjectFinding{}}
	seen := make(map[[2]string]bool, len(items))
	for i, obj := range items {
		if obj.APIVersion != from.api.APIVersion || obj.Kind != from.api.Kind {
			return nil, fmt.Errorf("object %d: expected source apiVersion and kind", i)
		}
		ns, _ := obj.Metadata["namespace"].(string)
		name, _ := obj.Metadata["name"].(string)
		if len(ns) > 63 || !storedNamespace.MatchString(ns) || len(name) > 253 || !storedName.MatchString(name) {
			return nil, fmt.Errorf("object %d: invalid metadata.namespace or metadata.name", i)
		}
		key := [2]string{ns, name}
		if seen[key] {
			return nil, fmt.Errorf("object %d: duplicate namespaced name", i)
		}
		seen[key] = true
		issues, err := obj.replay(from, to, fixed)
		if err != nil {
			return nil, fmt.Errorf("object %d: %w", i, err)
		}
		if len(issues) != 0 {
			result.Findings = append(result.Findings, ObjectFinding{Namespace: ns, Name: name, Issues: issues})
		}
	}
	result.Incompatible = len(result.Findings)
	result.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	return result, nil
}

func (obj storedObject) replay(from, to *boundMachine, fixed []Issue) ([]Issue, error) {
	if obj.Spec == nil || obj.Spec.Events == nil {
		return nil, errors.New("missing spec.events")
	}
	events := *obj.Spec.Events
	if len(events) > machineLimit {
		return nil, fmt.Errorf("spec.events exceeds %d codes", machineLimit)
	}
	if (obj.Spec.Value != nil) != (from.api.ConfigMap != nil) {
		return nil, errors.New("spec.value is required only for a ConfigMap projection")
	}
	issues := slices.Clip(fixed)
	if obj.Status != nil {
		if from.api.ConfigMap != nil {
			return nil, errors.New("unexpected status for a ConfigMap projection")
		}
		// Persisted phase may lag the history; it never seeds replay.
		if phase := obj.Status.Phase; phase != nil {
			if !slices.Contains(from.api.Phases, *phase) {
				return nil, errors.New("unknown source status.phase")
			}
			if to.api.ConfigMap == nil && !slices.Contains(to.api.Phases, *phase) {
				issues = append(issues, Issue{Reason: "PHASE_REMOVED", Field: "status.phase", From: *phase})
			}
		}
	}

	// Compare through the first differing state or unreadable byte. Still check
	// every source byte and report the first use of each changed code.
	a, b := from.initial, to.initial
	compare := true
	var reported [256]bool
	for i := 0; ; i++ {
		if compare && a != b {
			prefix := events[:i]
			issues = append(issues, Issue{Reason: "STATE_CHANGED", Field: "spec.events", From: a, To: b, History: &prefix})
			compare = false
		}
		if i == len(events) {
			return issues, nil
		}
		code := events[i]
		source, ok := from.codes[code]
		if !ok {
			return nil, fmt.Errorf("unknown source code at spec.events[%d]", i)
		}
		target, present := to.codes[code]
		if !reported[code] && source != target {
			reason := "CODE_REASSIGNED"
			if !present {
				reason = "CODE_REMOVED"
			}
			prefix := events[:i+1]
			issues = append(issues, Issue{Reason: reason, Field: "spec.events", From: source, To: target, History: &prefix})
			reported[code] = true
		}
		compare = compare && present
		if compare {
			a, b = from.next[a][code], to.next[b][code]
		}
	}
}
