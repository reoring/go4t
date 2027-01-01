package recipe

import (
	"fmt"
	"regexp"
	"slices"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/machinesynth"
)

const (
	machineGroup   = "machines.go4t.dev"
	machineVersion = "v1"
	machineLimit   = 64
)

// The binding can name the API and the sink but never supply a step or a
// decision. Without configMap the sole writer is the status projection.
type machineBinding struct {
	Kind      string            `json:"kind"`
	Plural    string            `json:"plural"`
	Events    map[string]string `json:"events"`
	ConfigMap *machineConfigMap `json:"configMap,omitempty"`
}

type machineConfigMap struct {
	When string `json:"when"`
	Key  string `json:"key"`
}

var (
	// Kubernetes defaults listKind to kind + "List". Both must fit one
	// 63-byte DNS label after case folding.
	machineKind   = regexp.MustCompile(`^[A-Z][A-Za-z0-9]{0,58}$`)
	machinePlural = regexp.MustCompile(`^[a-z][a-z0-9]{0,62}$`)
)

func parseMachineBinding(data []byte) (machineBinding, error) {
	var b machineBinding
	if err := contract.DecodeStrict(data, &b); err != nil {
		return b, err
	}
	if !machineKind.MatchString(b.Kind) {
		return b, fmt.Errorf("invalid machine kind: expected 1–59 alphanumeric characters starting with an uppercase letter")
	}
	if !machinePlural.MatchString(b.Plural) {
		return b, fmt.Errorf("invalid machine plural")
	}
	if len(b.Events) == 0 {
		return b, fmt.Errorf("expected a nonempty events mapping")
	}
	var seen [26]bool
	for _, code := range b.Events {
		if len(code) != 1 || code[0] < 'A' || code[0] > 'Z' || seen[code[0]-'A'] {
			return b, fmt.Errorf("expected distinct single uppercase ASCII event codes")
		}
		seen[code[0]-'A'] = true
	}
	if cm := b.ConfigMap; cm != nil {
		if cm.When == "" || !validDataKey(cm.Key) {
			return b, fmt.Errorf("expected configMap.when and a valid configMap.key")
		}
	}
	return b, nil
}

func (b machineBinding) validate(ir machinesynth.FiniteIR) error {
	if len(b.Events) != len(ir.Types.Event) {
		return fmt.Errorf("event binding must cover exactly the machine alphabet")
	}
	for _, name := range ir.Types.Event {
		if _, ok := b.Events[name]; !ok {
			return fmt.Errorf("event binding does not cover alphabet: missing %q", name)
		}
	}
	if cm := b.ConfigMap; cm != nil && !slices.Contains(ir.Types.State, cm.When) {
		return fmt.Errorf("unknown enabling state %q", cm.When)
	}
	return nil
}
