package testprobe

import (
	"errors"
	"go/token"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Limit subprocesses, not just distinct sites. A test may create many clients
// and repeatedly exercise the same site. The full run is outside this budget.
const observeTrialLimit = 32

type observeSite struct {
	Function string `json:"function"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Type     string `json:"type"`
}

type observeCalibration struct {
	observeSite
	Test          string `json:"test"`
	Assertion     string `json:"assertion"`
	Matched       int    `json:"matched"`
	Violations    int    `json:"violations"`
	UIDMismatches int    `json:"uid_mismatches"`
	RVMismatches  int    `json:"rv_mismatches"`
}

type observeEvidence struct {
	Hooks        int                  `json:"hooks"`
	Unsupported  int                  `json:"unsupported"`
	Guards       int                  `json:"guards"`
	Trials       int                  `json:"trials"`
	Limited      bool                 `json:"limited"`
	Sites        []observeCalibration `json:"sites"`
	Anchors      int                  `json:"anchors"`
	Matched      int                  `json:"matched"`
	Violations   int                  `json:"violations"`
	Unknown      int                  `json:"unknown"`
	Skipped      int                  `json:"skipped"`
	SkippedTests int                  `json:"skipped_tests"`
	Excluded     int                  `json:"excluded"`
}

// Observe calibrates exact-delete assertions and checks other tests using the
// same local binary. Neither a passing anchor nor the mere absence of a failure
// counts as an independent observation.
func Observe(p Package, build Build) (Report, error) {
	if !filepath.IsAbs(p.Dir) || !token.IsIdentifier(p.Name) || build == nil {
		return Report{}, errors.New("observe: invalid package or build function")
	}
	e := observeEvidence{Sites: []observeCalibration{}}
	report := func(verdict, reason string) Report {
		return Report{Verdict: verdict, Reason: reason, Evidence: e}
	}
	overlay, guards, err := observeDiscover(p, &e)
	if err != nil {
		return Report{}, err
	}
	if e.Hooks == 0 || len(guards) == 0 {
		return report("UNKNOWN", "no supported fake builder or explicit identity assertion"), nil
	}
	run, err := build(overlay)
	if err != nil {
		return Report{}, err
	}
	var tests []string
	for _, g := range guards {
		if len(tests) == 0 || tests[len(tests)-1] != g.test {
			tests = append(tests, g.test)
		}
	}
	sort.Strings(tests)
	calibrated := make(map[observeSite]int)
	for _, test := range tests {
		if e.Trials >= observeTrialLimit {
			e.Limited = true
			break
		}
		pattern := "^" + regexp.QuoteMeta(test) + "$"
		e.Trials++
		r, err := observeRun(run, pattern, observeEvent{})
		if err != nil {
			return Report{}, err
		}
		if !r.Passed {
			return report("TEST_FAILED", "unmodified calibration test failed"), nil
		}
		tr, ok := observeRead(r)
		if !ok || tr.status[test] != "PASS" {
			continue
		}
		if err := e.calibrate(run, pattern, test, tr, guards, calibrated); err != nil {
			return Report{}, err
		}
		if e.Limited {
			break
		}
	}
	r, err := observeRun(run, "", observeEvent{})
	if err != nil {
		return Report{}, err
	}
	if !r.Passed {
		return report("TEST_FAILED", "observed package tests failed"), nil
	}
	tr, ok := observeRead(r)
	if !ok {
		return report("UNKNOWN", "incomplete observation trace"), nil
	}
	e.count(tr, calibrated)
	switch {
	case e.Violations > 0:
		return report("VIOLATION", "delete preconditions differ from the calibrated identity"), nil
	case e.Matched > 0:
		return report("TESTED", ""), nil
	case len(e.Sites) == 0:
		return report("UNKNOWN", "no site rejected both omissions at the same assertion"), nil
	default:
		return report("UNKNOWN", "no independent observation at a calibrated site"), nil
	}
}

func (e *observeEvidence) calibrate(run Run, pattern, test string, tr observeTrace, guards []observeGuard, calibrated map[observeSite]int) error {
	// Walk backwards: candidate calls must precede both checks in the passing
	// test. Try the nearest call first if a site was exercised repeatedly.
	reached := make(map[int]uint8)
	var checked bool
	for i := len(tr.events) - 1; i >= 0; i-- {
		event := tr.events[i]
		if event.Test != test || event.Missing || event.Omit != "" {
			continue
		}
		if event.Guard != 0 {
			switch event.Field {
			case "UID":
				reached[event.Guard] |= 1
			case "RV":
				reached[event.Guard] |= 2
			}
			checked = checked || reached[event.Guard] == 3
			continue
		}
		if _, ok := calibrated[event.observeSite]; ok || !checked || !event.Known || !event.UID || !event.RV || event.Excluded {
			continue
		}
		if e.Trials+2 > observeTrialLimit {
			e.Limited = true
			break
		}
		reject := func(field string) (int, error) {
			e.Trials++
			event.Omit = field
			r, err := observeRun(run, pattern, event)
			if err != nil {
				return 0, err
			}
			return observeRejection(r, event, guards), nil
		}
		uid, err := reject("UID")
		if err != nil {
			return err
		}
		if uid == 0 || reached[uid] != 3 {
			continue
		}
		rv, err := reject("RV")
		if err != nil {
			return err
		}
		if rv == uid {
			calibrated[event.observeSite] = len(e.Sites)
			e.Sites = append(e.Sites, observeCalibration{observeSite: event.observeSite, Test: test, Assertion: guards[uid-1].line})
		}
	}
	return nil
}

func (e *observeEvidence) count(tr observeTrace, calibrated map[observeSite]int) {
	for _, status := range tr.status {
		if status == "SKIP" {
			e.SkippedTests++
		}
	}
	for _, event := range tr.events {
		if event.Guard != 0 {
			continue
		}
		root, _, _ := strings.Cut(event.Test, "/")
		index, scoped := calibrated[event.observeSite]
		switch {
		case tr.status[event.Test] == "SKIP" || tr.status[root] == "SKIP":
			e.Skipped++
		case event.Excluded:
			e.Excluded++
		case !scoped || !event.Known || tr.status[event.Test] != "PASS" || tr.status[root] != "PASS":
			e.Unknown++
		case root == e.Sites[index].Test:
			e.Anchors++
		case event.UID && event.RV:
			e.Matched++
			e.Sites[index].Matched++
		default:
			e.Violations++
			site := &e.Sites[index]
			site.Violations++
			if !event.UID {
				site.UIDMismatches++
			}
			if !event.RV {
				site.RVMismatches++
			}
		}
	}
}
