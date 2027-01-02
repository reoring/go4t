package testprobe

import (
	"go/parser"
	"strings"
	"testing"
)

func TestObserveChecksRequireOneCapture(t *testing.T) {
	for _, tc := range []struct {
		condition string
		want      bool
	}{
		{"p == nil || p.UID == nil || *p.UID != x.UID || (p.ResourceVersion == nil || *p.ResourceVersion != x.ResourceVersion)", true},
		{"p.UID == nil || *p.UID != x.UID || q.ResourceVersion == nil || *q.ResourceVersion != x.ResourceVersion", false},
		{"p.UID == nil || p.ResourceVersion == nil", false},
		{"p.UID == nil || *p.UID != x.UID || *p.ResourceVersion != x.ResourceVersion", false},
	} {
		expr, err := parser.ParseExpr(tc.condition)
		if err != nil {
			t.Fatal(err)
		}
		uid, rv := observeChecks(expr)
		if (uid != nil && rv != nil) != tc.want {
			t.Errorf("wrong guard classification for %s", tc.condition)
		}
	}
}

const observeFailedTrial = `go4t-observe: start
=== RUN   TestAnchor
go4t-observe: pending
go4t-observe: {"Test":"TestAnchor","Function":"retire","File":"item.go","Line":6,"Type":"fixture.Item","Serial":1,"Known":true,"UID":true,"RV":true,"Omit":"UID"}
go4t-observe: {"Test":"TestAnchor","Guard":1,"Field":"UID","Missing":true}
    item_test.go:21: identity mismatch
--- FAIL: TestAnchor (0.00s)
FAIL
`

func TestObserveRejectsUnrelatedFailures(t *testing.T) {
	target := observeEvent{
		observeSite: observeSite{"retire", "item.go", 6, "fixture.Item"},
		Test:        "TestAnchor", Serial: 1, Known: true, UID: true, RV: true, Omit: "UID",
	}
	guards := []observeGuard{{"TestAnchor", "item_test.go:21"}}
	if observeRejection(Result{Output: []byte(observeFailedTrial)}, target, guards) != 1 {
		t.Fatal("missed completed rejection")
	}
	for _, tc := range []struct{ from, to string }{
		{"item_test.go:21:", "other_item_test.go:21:"},
		{"item_test.go:21:", "item_test.go:210:"},
		{`"Field":"UID"`, `"Field":"RV"`},
		{`"Missing":true`, `"Missing":false`},
		{`"Line":6`, `"Line":7`},
		{`"Serial":1`, `"Serial":2`},
		{"--- FAIL: TestAnchor", "--- SKIP: TestAnchor"},
		{"--- FAIL:", "panic: test timed out after 1s\n--- FAIL:"},
		{"--- FAIL:", "go4t-observe: pending\n--- FAIL:"},
		{"go4t-observe: start", ""},
		{"\nFAIL\n", "\n"},
	} {
		trial := strings.Replace(observeFailedTrial, tc.from, tc.to, 1)
		if observeRejection(Result{Output: []byte(trial)}, target, guards) != 0 {
			t.Errorf("accepted trial with %q replaced by %q", tc.from, tc.to)
		}
	}
}

func TestObserveRequiresSameAssertionForBothOmissions(t *testing.T) {
	guards := []observeGuard{{"TestAnchor", "item_test.go:21"}, {"TestAnchor", "item_test.go:35"}}
	tr := observeTrace{events: []observeEvent{
		{observeSite: observeSite{"retire", "item.go", 6, "fixture.Item"}, Test: "TestAnchor", Serial: 1, Known: true, UID: true, RV: true},
		{Test: "TestAnchor", Guard: 1, Field: "UID"},
		{Test: "TestAnchor", Guard: 1, Field: "RV"},
		{Test: "TestAnchor", Guard: 2, Field: "UID"},
		{Test: "TestAnchor", Guard: 2, Field: "RV"},
	}}
	for _, same := range []bool{true, false} {
		run := func(pattern string, env ...string) (Result, error) {
			trial := observeFailedTrial
			if strings.Contains(env[0], `"Omit":"RV"`) {
				trial = strings.ReplaceAll(trial, `:"UID"`, `:"RV"`)
				if !same {
					trial = strings.NewReplacer(`"Guard":1`, `"Guard":2`, "item_test.go:21", "item_test.go:35").Replace(trial)
				}
			}
			return Result{Output: []byte(trial)}, nil
		}
		var evidence observeEvidence
		if err := evidence.calibrate(run, "^TestAnchor$", "TestAnchor", tr, guards, make(map[observeSite]int)); err != nil {
			t.Fatal(err)
		}
		if (len(evidence.Sites) == 1) != same {
			t.Errorf("same assertion = %v, calibrated sites: %v", same, evidence.Sites)
		}
	}
}

func TestObserveCountsOnlyIndependentCalls(t *testing.T) {
	site := observeSite{"retire", "item.go", 6, "fixture.Item"}
	otherLine, otherType := site, site
	otherLine.Line++
	otherType.Type = "fixture.Peer"
	e := observeEvidence{Sites: []observeCalibration{{observeSite: site, Test: "TestAnchor"}}}
	tr := observeTrace{
		status: map[string]string{"TestAnchor": "PASS", "TestSkipped": "SKIP", "TestOther": "PASS"},
		events: []observeEvent{
			{observeSite: site, Test: "TestAnchor", Known: true, UID: true, RV: true},
			{observeSite: site, Test: "TestSkipped", Known: true},
			{Test: "TestOther", Excluded: true},
			{observeSite: otherLine, Test: "TestOther", Known: true, UID: true, RV: true},
			{observeSite: otherType, Test: "TestOther", Known: true, UID: true, RV: true},
			{observeSite: site, Test: "TestOther"},
			{observeSite: site, Test: "TestOther", Known: true, UID: true},
		},
	}
	e.count(tr, map[observeSite]int{site: 0})
	if e.Matched != 0 || e.Unknown != 3 || e.Anchors != 1 || e.Excluded != 1 || e.Skipped != 1 || e.Violations != 1 || e.Sites[0].RVMismatches != 1 {
		t.Fatalf("wrong observation scope: %+v", e)
	}
}
