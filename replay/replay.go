// Package replay runs one attributed model counterexample against an
// application-owned Go test fixture. It neither explores nor proves safety.
package replay

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
)

// Adapter must honor the context and report disabled or unobservable steps
// as errors. Apply receives an adapter event, not a model constructor. The
// test owns the fixture, including cleanup after a partial replay.
type Adapter[T any] interface {
	Reset(context.Context) error
	Apply(context.Context, string) error
	Observe(context.Context) (T, error)
}

// Config identifies this test independently of the source model. Events
// maps every model constructor, including unused ones, to a distinct adapter
// event. Timeout is a positive budget for the whole fixture run.
type Config struct {
	Test         string
	AdapterBuild string
	Predicate    string
	TargetBuild  string
	Events       map[string]string
	Timeout      time.Duration
}

type Outcome string

const (
	Reproduced    Outcome = "REPRODUCED"
	NotReproduced Outcome = "NOT_REPRODUCED"
	Diverged      Outcome = "DIVERGED"
	Inconclusive  Outcome = "INCONCLUSIVE"
)

// Result records the first differing, failing or final prefix (0 is the
// initial state). Only a complete safe run carries a verdict, TESTED. Neither
// observations nor adapter diagnostics are serialized as evidence.
type Result struct {
	SubjectSHA256  string         `json:"subject_sha256"`
	ContractSHA256 string         `json:"contract_sha256"`
	TraceSHA256    string         `json:"trace_sha256"`
	Tool           string         `json:"tool"`
	Target         string         `json:"target"`
	Test           string         `json:"test"`
	AdapterBuild   string         `json:"adapter_build"`
	Predicate      string         `json:"predicate"`
	TargetBuild    string         `json:"target_build"`
	Outcome        Outcome        `json:"outcome"`
	Prefix         int            `json:"prefix"`
	Violation      string         `json:"violation,omitempty"`
	Verdict        verify.Verdict `json:"verdict,omitempty"`
}

// Run consumes original search and --replay JSON reports for the same
// contracted model. The independent violation predicate returns "" for a
// safe observation, otherwise the first violated invariant's name. It must
// terminate. Only the source invariant at the exact source prefix matches.
// Invalid inputs return a zero Result before Reset. Runtime errors return
// Inconclusive and the error; no operation is retried.
func Run[T any](ctx context.Context, source, modelReplay []byte, cfg Config, adapter Adapter[T], violation func(T) string) (Result, error) {
	if ctx == nil || missing(adapter) || violation == nil {
		return Result{}, errors.New("replay requires a context, adapter and violation predicate")
	}
	if strings.TrimSpace(cfg.Test) == "" || strings.TrimSpace(cfg.Predicate) == "" ||
		!contract.ValidBuild(cfg.AdapterBuild) || !contract.ValidBuild(cfg.TargetBuild) {
		return Result{}, errors.New("replay requires test and predicate IDs and immutable adapter and target builds")
	}
	if cfg.Timeout <= 0 {
		return Result{}, errors.New("replay timeout must be positive")
	}
	var search, replay contract.ModelReport
	if err := contract.DecodeStrict(source, &search); err != nil {
		return Result{}, fmt.Errorf("search report: %w", err)
	}
	if err := contract.DecodeStrict(modelReplay, &replay); err != nil {
		return Result{}, fmt.Errorf("model replay report: %w", err)
	}
	if err := contract.ValidatePair(search, replay); err != nil {
		return Result{}, err
	}
	c := search.Contract
	if err := validateEvents(c.Trace.Alphabet, cfg.Events); err != nil {
		return Result{}, err
	}
	// Resolve into the private decoded path before any fixture code can
	// mutate the caller's map. The original trace remains in c.Trace.
	path := search.Events
	for i, event := range path {
		path[i] = cfg.Events[event]
	}
	result := Result{
		SubjectSHA256: c.SubjectSHA256, ContractSHA256: c.ContractSHA256, TraceSHA256: c.Trace.SHA256,
		Tool: c.Tool, Target: c.Target, Test: cfg.Test, AdapterBuild: cfg.AdapterBuild,
		Predicate: cfg.Predicate, TargetBuild: cfg.TargetBuild, Outcome: Inconclusive,
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	for {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		var err error
		if result.Prefix == 0 {
			err = adapter.Reset(ctx)
		} else {
			err = adapter.Apply(ctx, path[result.Prefix-1])
		}
		if err != nil {
			return result, fmt.Errorf("replay prefix %d: %w", result.Prefix, err)
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		value, err := adapter.Observe(ctx)
		if err != nil {
			return result, fmt.Errorf("observe prefix %d: %w", result.Prefix, err)
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		name := violation(value)
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if name != "" {
			result.Violation = name
			result.Outcome = Diverged
			if name == c.Target && result.Prefix == len(path) {
				result.Outcome = Reproduced
			}
			return result, nil
		}
		if result.Prefix == len(path) {
			result.Outcome, result.Verdict = NotReproduced, verify.Tested
			return result, nil
		}
		result.Prefix++
	}
}

// A typed nil pointer passed as an Adapter is not a nil interface.
func missing(adapter any) bool {
	v := reflect.ValueOf(adapter)
	switch v.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	}
	return false
}

func validateEvents(alphabet []string, events map[string]string) error {
	if len(events) != len(alphabet) {
		return errors.New("replay events must map exactly the model alphabet")
	}
	seen := make(map[string]bool, len(events))
	for _, name := range alphabet {
		event := events[name]
		if strings.TrimSpace(event) == "" || seen[event] {
			return fmt.Errorf("missing or duplicate adapter event for %q", name)
		}
		seen[event] = true
	}
	return nil
}
