// Package explore checks safety over reachable states of a pure transition system.
package explore

import (
	"fmt"
	"reflect"
	"time"

	"github.com/reoring/go4t/verify"
)

// Search checks each distinct state once, in breadth-first order. The caller
// supplies the complete event alphabet in tie-breaking order, with distinct
// fmt.Sprint names for replay. Both step and safe must be pure and terminating;
// timeouts are cooperative, checked between calls.
func Search[S comparable, E any](initial S, events []E, step func(S, E) S, safe func(S) bool, limits verify.Limits) verify.Report {
	if reason := unsupported(step, safe); reason != "" {
		return verify.Report{Verdict: verify.Unsupported, Reason: reason}
	}
	if limits.States < 0 || limits.Timeout < 0 {
		return verify.Report{Verdict: verify.Unsupported, Reason: "state and timeout limits must be nonnegative"}
	}
	var deadline time.Time
	if limits.Timeout > 0 {
		deadline = time.Now().Add(limits.Timeout)
	}
	expired := func() bool { return limits.Timeout > 0 && !time.Now().Before(deadline) }
	if !safe(initial) {
		return verify.Report{Verdict: verify.Counterexample, Checked: 1}
	}
	if expired() {
		return bounded(1, "timeout")
	}
	if len(events) == 0 {
		return verify.Report{Verdict: verify.Exhaustive, Checked: 1}
	}

	// The FIFO doubles as a predecessor table. Check on discovery so a
	// later state limit cannot hide a violation already in the queue.
	type node struct {
		state         S
		parent, event int
	}
	queue := []node{{state: initial}}
	seen := map[S]struct{}{initial: {}}
	for head, depth := 0, 0; head < len(queue); depth++ {
		if depth == limits.Depth {
			return bounded(len(queue), "depth limit")
		}
		for end := len(queue); head < end; head++ {
			for index, event := range events {
				next := step(queue[head].state, event)
				if expired() {
					return bounded(len(queue), "timeout")
				}
				if _, ok := seen[next]; ok {
					continue
				}
				if len(queue) == limits.States {
					return bounded(len(queue), "state limit")
				}
				if !safe(next) {
					path := make([]string, depth+1)
					path[depth] = fmt.Sprint(event)
					for at, i := head, depth; i > 0; i-- {
						path[i-1] = fmt.Sprint(events[queue[at].event])
						at = queue[at].parent
					}
					return verify.Report{Verdict: verify.Counterexample, Checked: uint64(len(queue) + 1), Events: path}
				}
				seen[next] = struct{}{}
				queue = append(queue, node{state: next, parent: head, event: index})
				if expired() {
					return bounded(len(queue), "timeout")
				}
			}
		}
	}
	return verify.Report{Verdict: verify.Exhaustive, Checked: uint64(len(queue))}
}

func bounded(checked int, reason string) verify.Report {
	return verify.Report{Verdict: verify.Bounded, Checked: uint64(checked), Reason: reason}
}

// Replay checks a single named trace, including its initial state. The first
// violating prefix is a counterexample; a safe trace says nothing about others.
func Replay[S comparable, E any](initial S, events []E, step func(S, E) S, safe func(S) bool, path []string) verify.Report {
	if reason := unsupported(step, safe); reason != "" {
		return verify.Report{Verdict: verify.Unsupported, Reason: reason}
	}
	byName, reason := resolve(events, path)
	if reason != "" {
		return verify.Report{Verdict: verify.Unsupported, Reason: reason}
	}
	if !safe(initial) {
		return verify.Report{Verdict: verify.Counterexample, Checked: 1}
	}
	state := initial
	seen := map[S]struct{}{initial: {}}
	for i, name := range path {
		state = step(state, events[byName[name]])
		if _, ok := seen[state]; ok {
			continue
		}
		seen[state] = struct{}{}
		if !safe(state) {
			return verify.Report{Verdict: verify.Counterexample, Checked: uint64(len(seen)), Events: path[:i+1]}
		}
	}
	return verify.Report{Verdict: verify.Tested, Checked: uint64(len(seen))}
}

// Resolve the whole trace before executing it: even a suffix after a
// violation must consist of real, unambiguous event names.
func resolve[E any](events []E, path []string) (map[string]int, string) {
	if len(path) == 0 {
		return nil, ""
	}
	byName := make(map[string]int, len(events))
	for i, event := range events {
		name := fmt.Sprint(event)
		if _, exists := byName[name]; exists {
			byName[name] = -1
		} else {
			byName[name] = i
		}
	}
	for _, name := range path {
		index, ok := byName[name]
		if !ok {
			return nil, fmt.Sprintf("unknown event %q", name)
		}
		if index < 0 {
			return nil, fmt.Sprintf("ambiguous event %q", name)
		}
	}
	return byName, ""
}

func unsupported[S comparable, E any](step func(S, E) S, safe func(S) bool) string {
	if step == nil || safe == nil {
		return "step and safe must be non-nil"
	}
	if t := reflect.TypeFor[S](); !valueType(t) {
		return fmt.Sprintf("unsupported state type %s", t)
	}
	return ""
}

// comparable alone permits mutable references, dynamically unhashable
// interface values and non-reflexive floating-point values (NaNs).
func valueType(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	case reflect.Array:
		return valueType(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if !valueType(t.Field(i).Type) {
				return false
			}
		}
		return true
	default:
		return false
	}
}
