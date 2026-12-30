package replay

import (
	"fmt"
	"slices"
	"strings"

	"github.com/reoring/go4t/internal/contract"
	c "github.com/reoring/go4t/verify/conformance"
)

// DecodeSuite requires a separately trusted digest. No fixture is executed
// and a partial or edited suite is not usable as an expected result.
func DecodeSuite(data []byte, pin string) (*c.Suite, error) {
	var s c.Suite
	if err := contract.DecodeStrict(data, &s); err != nil {
		return nil, fmt.Errorf("invalid trace suite: %w", err)
	}
	if err := s.Validate(pin); err != nil {
		return nil, err
	}
	return &s, nil
}

// Attribution identifies the comparison protocol, not a single command
// sequence. This is invariant under shrinking. Code that implements the
// callbacks must be covered by the caller's immutable plan/build IDs.
func validatePlan[T any](s *c.Suite, p Plan[T]) (string, error) {
	return validateBoundary(s, p, p.Expand == nil)
}

func validateBoundary[T any](s *c.Suite, p Plan[T], identity bool) (string, error) {
	if s == nil {
		return "", fmt.Errorf("missing suite")
	}
	if err := s.Validate(p.SuiteDigest); err != nil {
		return "", err
	}
	if strings.TrimSpace(p.Test) == "" || !contract.ValidBuild(p.TargetBuild) || !contract.ValidBuild(p.AdapterBuild) || !contract.ValidBuild(p.PlanBuild) || p.Timeout <= 0 || p.Project == nil || len(p.Commands) == 0 {
		return "", fmt.Errorf("expected a named test, immutable builds, timeout, projection and commands")
	}
	if err := validateCommands(s, p.Commands, identity); err != nil {
		return "", err
	}
	return contract.Fingerprint("go4t-conform-v1", s.Digest, p.Test, p.TargetBuild, p.AdapterBuild, p.PlanBuild, p.Timeout.String(), contract.Fingerprint(p.Commands...)), nil
}

func validateCommands(s *c.Suite, commands []string, identity bool) error {
	seen := make(map[string]bool, len(commands))
	for _, cmd := range commands {
		if strings.TrimSpace(cmd) == "" || seen[cmd] {
			return fmt.Errorf("empty or duplicate command")
		}
		seen[cmd] = true
		if identity && !slices.Contains(s.Alphabet, cmd) {
			return fmt.Errorf("unknown identity command %q", cmd)
		}
	}
	return nil
}

// expandStep computes only from the pre-state and the selected input. The
// declared model marks and cost ceiling can be extended but never erased.
func expandStep[T any](s *c.Suite, p Plan[T], from int, cmd string) (Expansion, int, c.Observation, error) {
	if !slices.Contains(p.Commands, cmd) {
		return Expansion{}, 0, c.Observation{}, c.ErrUnavailable
	}
	x := Expansion{Events: []string{cmd}}
	if p.Expand != nil {
		var ok bool
		x, ok = p.Expand(from, cmd)
		if !ok {
			return Expansion{}, 0, c.Observation{}, c.ErrUnavailable
		}
	}
	return applyExpansion(s, from, x)
}

func applyExpansion(s *c.Suite, from int, x Expansion) (Expansion, int, c.Observation, error) {
	x.Events = slices.Clone(x.Events)
	to, want, err := s.Advance(from, x.Events)
	if err != nil {
		return Expansion{}, 0, c.Observation{}, err
	}
	for _, mark := range x.Additional {
		if !c.IsValidMark(mark) {
			return Expansion{}, 0, c.Observation{}, fmt.Errorf("invalid additional mark")
		}
	}
	want.Marks = append(want.Marks, x.Additional...)
	if x.Cost != nil {
		if want.Cost != nil && *x.Cost > *want.Cost {
			return Expansion{}, 0, c.Observation{}, fmt.Errorf("plan relaxes model cost")
		}
		cost := *x.Cost
		want.Cost = &cost
	}
	return x, to, want, nil
}
