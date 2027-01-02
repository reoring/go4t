package testprobe

import (
	"bytes"
	"encoding/json"
)

// This is also the wire format of a perturbation request. Test may contain
// dynamic subtest data: only publish the static guard name from the AST.
type observeEvent struct {
	observeSite
	Test                     string
	Serial                   uint64
	Excluded, Known, UID, RV bool
	Omit                     string
	Guard                    int
	Field                    string
	Missing                  bool
}

type observeTrace struct {
	events []observeEvent
	status map[string]string
}

func observeRun(run Run, pattern string, target observeEvent) (Result, error) {
	var request []byte
	if target.Omit != "" {
		var err error
		request, err = json.Marshal(target)
		if err != nil {
			return Result{}, err
		}
	}
	// Always override the inherited environment, including in both clean runs.
	return run(pattern, "GO4T_OBSERVE_OMIT="+string(request))
}

// Require both ends of the binary's output, a terminal status for every
// contributing test, and a return from every Delete (even for recovered panics).
func observeRead(r Result) (observeTrace, bool) {
	tr := observeTrace{status: make(map[string]string)}
	end := "\nFAIL"
	if r.Passed {
		end = "\nPASS"
	}
	if !bytes.HasSuffix(bytes.TrimSpace(r.Output), []byte(end)) {
		return tr, false
	}
	started, pending := false, 0
	var count, last uint64
	for rest := r.Output; len(rest) > 0; {
		var line []byte
		line, rest, _ = bytes.Cut(rest, []byte("\n"))
		if data, ok := bytes.CutPrefix(line, []byte("go4t-observe: ")); ok {
			switch string(data) {
			case "start":
				if started {
					return tr, false
				}
				started = true
			case "pending":
				pending++
			default:
				var event observeEvent
				if json.Unmarshal(data, &event) != nil || event.Test == "" {
					return tr, false
				}
				if event.Guard == 0 {
					pending--
					if pending < 0 || event.Serial == 0 {
						return tr, false
					}
					count++
					last = max(last, event.Serial)
				}
				tr.events = append(tr.events, event)
			}
			if !started {
				return tr, false
			}
			continue
		}
		line = bytes.TrimSpace(line)
		if bytes.HasPrefix(line, []byte("panic:")) || bytes.HasPrefix(line, []byte("fatal error:")) || bytes.HasPrefix(line, []byte("test timed out")) {
			return tr, false
		}
		if summary, ok := bytes.CutPrefix(line, []byte("--- ")); ok {
			status, tail, ok := bytes.Cut(summary, []byte(": "))
			if ok && (string(status) == "PASS" || string(status) == "FAIL" || string(status) == "SKIP") {
				name, _, _ := bytes.Cut(tail, []byte(" "))
				tr.status[string(name)] = string(status)
			}
		}
	}
	for _, event := range tr.events {
		if tr.status[event.Test] == "" {
			return tr, false
		}
	}
	return tr, started && pending == 0 && count == last
}

// A non-zero exit, or even the right filename in a stack trace, is not an
// oracle. Require the targeted call to have returned, the corresponding nil
// check to have fired, and testing.T to report that exact assertion line.
func observeRejection(r Result, target observeEvent, guards []observeGuard) int {
	if r.Passed {
		return 0
	}
	tr, ok := observeRead(r)
	if !ok || tr.status[target.Test] != "FAIL" {
		return 0
	}
	perturbed := false
	for _, event := range tr.events {
		if event == target {
			perturbed = true
			continue
		}
		if !perturbed || event.Test != target.Test || !event.Missing || event.Field != target.Omit || event.Guard < 1 || event.Guard > len(guards) {
			continue
		}
		guard := guards[event.Guard-1]
		if guard.test != target.Test {
			continue
		}
		prefix := []byte(guard.line + ":")
		for rest := r.Output; len(rest) > 0; {
			var line []byte
			line, rest, _ = bytes.Cut(rest, []byte("\n"))
			if bytes.HasPrefix(bytes.TrimSpace(line), prefix) {
				return event.Guard
			}
		}
	}
	return 0
}
