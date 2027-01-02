package recipe

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/reoring/go4t/internal/machinesynth"
)

// CompareAPI consumes the same checked pair as the model report. Binding
// changes cannot cause another search or select a different implementation.
func CompareAPI(pair *machinesynth.CheckedDiff, before, after APIInput) (*APIReport, error) {
	a, err := bindAPI(pair.Before, before.Binding)
	if err != nil {
		return nil, fmt.Errorf("before binding: %w", err)
	}
	b, err := bindAPI(pair.After, after.Binding)
	if err != nil {
		return nil, fmt.Errorf("after binding: %w", err)
	}
	forward, err := compareDirection(a, b, pair.Model.Backward, before.Objects)
	if err != nil {
		return nil, fmt.Errorf("before objects: %w", err)
	}
	reverse, err := compareDirection(b, a, pair.Model.Rollback, after.Objects)
	if err != nil {
		return nil, fmt.Errorf("after objects: %w", err)
	}
	return &APIReport{Version: 1, Profile: "history-api", Model: pair.Model, Before: a.api, After: b.api, Backward: forward, Rollback: reverse}, nil
}

func bindAPI(ir machinesynth.FiniteIR, data []byte) (*boundMachine, error) {
	b, err := parseMachineBinding(data)
	if err != nil {
		return nil, err
	}
	if err := b.validate(ir); err != nil {
		return nil, err
	}
	crd, err := b.crdBytes(ir.Types.State)
	if err != nil {
		return nil, err
	}
	api := APIContract{
		BindingSHA256: fmt.Sprintf("%x", sha256.Sum256(data)), CRDSHA256: fmt.Sprintf("%x", sha256.Sum256(crd)),
		APIVersion: machineGroup + "/" + machineVersion, Kind: b.Kind, Plural: b.Plural, Events: b.Events, ConfigMap: b.ConfigMap,
	}
	if b.ConfigMap == nil {
		api.Phases = slices.Clone(ir.Types.State)
		slices.Sort(api.Phases)
	}
	m := &boundMachine{api: api, initial: ir.Machine.Initial, codes: make(map[byte]string, len(b.Events)), next: make(map[string]map[byte]string, len(ir.Types.State))}
	for event, code := range b.Events {
		m.codes[code[0]] = event
	}
	for _, s := range ir.Types.State {
		m.next[s] = make(map[byte]string, len(b.Events))
	}
	for _, row := range ir.Rows {
		m.next[row[0]][b.Events[row[1]][0]] = row[2]
	}
	return m, nil
}

// These differences apply even to an empty history. A change of writer is
// not a data migration: the old key or status can otherwise be left behind.
func fixedIssues(from, to APIContract) []Issue {
	issues := []Issue{}
	change := func(reason, field, a, b string) {
		if a != b {
			issues = append(issues, Issue{Reason: reason, Field: field, From: a, To: b})
		}
	}
	change("KIND_CHANGED", "kind", from.Kind, to.Kind)
	change("PLURAL_CHANGED", "plural", from.Plural, to.Plural)
	a, b := from.ConfigMap, to.ConfigMap
	switch {
	case a == nil && b != nil:
		change("SINK_CHANGED", "projection", "status.phase", "configMap")
		change("VALUE_REQUIRED", "spec.value", "absent", "required string")
	case a != nil && b == nil:
		change("SINK_CHANGED", "projection", "configMap", "status.phase")
		change("VALUE_DROPPED", "spec.value", "required string", "absent")
	case a != nil && b != nil:
		change("KEY_CHANGED", "configMap.key", a.Key, b.Key)
		change("WHEN_CHANGED", "configMap.when", a.When, b.When)
	}
	return issues
}

func compareDirection(from, to *boundMachine, model machinesynth.Compatibility, objects []byte) (APIDirection, error) {
	fixed := fixedIssues(from.api, to.api)
	d := APIDirection{Issues: fixed}
	// Both generated schemas use the same length and append-only rule.
	// Inclusion reduces to the alphabet, but inclusion alone cannot detect
	// a reassignment of an already admitted byte.
	for code := byte('A'); code <= 'Z'; code++ {
		a, b := from.codes[code], to.codes[code]
		if a == "" || a == b {
			continue
		}
		reason := "CODE_REASSIGNED"
		if b == "" {
			reason = "CODE_REMOVED"
		}
		h := string(code)
		d.Issues = append(d.Issues, Issue{Reason: reason, Field: "spec.events", From: a, To: b, History: &h})
	}
	if from.api.ConfigMap == nil && to.api.ConfigMap == nil {
		for _, phase := range from.api.Phases {
			if !slices.Contains(to.api.Phases, phase) {
				d.Issues = append(d.Issues, Issue{Reason: "PHASE_REMOVED", Field: "status.phase", From: phase})
			}
		}
	}
	// A missing constructor already has a one-byte issue above. Translate
	// a model witness only when the same bytes still mean the same events.
	if w := model.Witness; w != nil && w.Before != "" && w.After != "" {
		var history strings.Builder
		for _, event := range w.Events {
			code := from.api.Events[event]
			if code != to.api.Events[event] {
				break
			}
			history.WriteString(code)
		}
		if history.Len() == len(w.Events) {
			h := history.String()
			a, b := from.initial, to.initial
			for i := range len(h) {
				a, b = from.next[a][h[i]], to.next[b][h[i]]
			}
			d.Issues = append(d.Issues, Issue{Reason: "STATE_CHANGED", Field: "spec.events", From: a, To: b, History: &h})
		}
	}
	if objects != nil {
		var err error
		d.Stored, err = checkStored(objects, from, to, fixed)
		if err != nil {
			return APIDirection{}, err
		}
	}
	d.Compatible = model.Compatible && len(d.Issues) == 0 && (d.Stored == nil || d.Stored.Incompatible == 0)
	return d, nil
}
