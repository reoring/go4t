package recipe

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func storedPublication(revoke bool) *boundMachine {
	m := &boundMachine{
		api:     APIContract{APIVersion: "machines.go4t.dev/v1", Kind: "Publication", Phases: []string{"Waiting", "Approved", "Live"}},
		initial: "Waiting",
		codes:   map[byte]string{'A': "Approve", 'P': "Publish"},
		next: map[string]map[byte]string{
			"Waiting":  {'A': "Approved", 'P': "Waiting"},
			"Approved": {'A': "Approved", 'P': "Live"},
			"Live":     {'A': "Live", 'P': "Live"},
		},
	}
	if revoke {
		m.codes['R'] = "Revoke"
		m.next["Waiting"]['R'], m.next["Approved"]['R'], m.next["Live"]['R'] = "Waiting", "Waiting", "Live"
	}
	return m
}

const storedJSON = `{"apiVersion":"machines.go4t.dev/v1","kind":"Publication","metadata":{"namespace":"test","name":"release.1"},"spec":{"events":"AP"}}`

func TestStoredRollback(t *testing.T) {
	from, to := storedPublication(true), storedPublication(false)
	stale := strings.TrimSuffix(storedJSON, "}") + `,"status":{"phase":"Waiting"}}`
	revoked := `{"apiVersion":"machines.go4t.dev/v1","kind":"Publication","metadata":{"namespace":"other","name":"release.1","uid":"private-id","resourceVersion":"179","generation":2,"managedFields":[{"manager":"private-manager"}],"labels":{"app":"private-label"},"annotations":{"note":"private-note"}},"spec":{"events":"ARRAP"}}`
	prefix := "AR"
	for _, envelope := range []string{`"apiVersion":"v1","kind":"List"`, `"apiVersion":"machines.go4t.dev/v1","kind":"PublicationList"`} {
		data := []byte(`{` + envelope + `,"metadata":{"resourceVersion":"179"},"items":[` + stale + `,` + revoked + `]}`)
		got, err := checkStored(data, from, to, nil)
		want := &StoredCheck{SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Checked: 2, Incompatible: 1, Findings: []ObjectFinding{
			{Namespace: "other", Name: "release.1", Issues: []Issue{{Reason: "CODE_REMOVED", Field: "spec.events", From: "Revoke", History: &prefix}}},
		}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("rollback: %+v, %v; want %+v", got, err, want)
		}
		got, err = checkStored([]byte(`{`+envelope+`,"items":[]}`), from, to, nil)
		if err != nil || got.Checked != 0 || got.Incompatible != 0 || len(got.Findings) != 0 {
			t.Fatalf("empty list: %+v, %v", got, err)
		}
	}
}

func TestStoredFirstChangedPrefix(t *testing.T) {
	from := storedPublication(false)
	for _, tc := range []struct {
		events, prefix, before, after string
		change                        func(*boundMachine)
	}{
		{"", "", "Waiting", "Approved", func(m *boundMachine) { m.initial = "Approved" }},
		// Both end in Live, but after A the new reader is already there.
		{"AP", "A", "Approved", "Live", func(m *boundMachine) { m.next["Waiting"]['A'] = "Live" }},
		{"APP", "AP", "Live", "Approved", func(m *boundMachine) { m.next["Approved"]['P'] = "Approved" }},
	} {
		to := storedPublication(false)
		tc.change(to)
		got, err := checkStored([]byte(strings.Replace(storedJSON, "AP", tc.events, 1)), from, to, nil)
		want := []Issue{{Reason: "STATE_CHANGED", Field: "spec.events", From: tc.before, To: tc.after, History: &tc.prefix}}
		if err != nil || len(got.Findings) != 1 || !reflect.DeepEqual(got.Findings[0].Issues, want) {
			t.Fatalf("events %q: %+v, %v; want %+v", tc.events, got, err, want)
		}
	}
}

func TestStoredIssueScope(t *testing.T) {
	from, to := storedPublication(false), storedPublication(false)
	to.api.Kind = "Notice"
	to.api.Phases = []string{"Waiting", "Approved"}
	to.codes['A'] = "Accept"
	to.next["Approved"]['P'] = "Approved"
	fixed := []Issue{{Reason: "KIND_CHANGED", Field: "kind", From: "Publication", To: "Notice"}, {Reason: "guard"}}
	data := []byte(`{"apiVersion":"v1","kind":"List","items":[
		{"apiVersion":"machines.go4t.dev/v1","kind":"Publication","metadata":{"namespace":"test","name":"one"},"spec":{"events":"PA"},"status":{"phase":"Live"}},
		{"apiVersion":"machines.go4t.dev/v1","kind":"Publication","metadata":{"namespace":"test","name":"two"},"spec":{"events":""},"status":{}}]}`)
	got, err := checkStored(data, from, to, fixed[:1])
	prefix := "PA"
	want := []ObjectFinding{
		{Namespace: "test", Name: "one", Issues: []Issue{fixed[0],
			{Reason: "PHASE_REMOVED", Field: "status.phase", From: "Live"},
			{Reason: "CODE_REASSIGNED", Field: "spec.events", From: "Approve", To: "Accept", History: &prefix},
		}},
		{Namespace: "test", Name: "two", Issues: []Issue{fixed[0]}},
	}
	if err != nil || got.Incompatible != 2 || !reflect.DeepEqual(got.Findings, want) || fixed[1].Reason != "guard" {
		t.Fatalf("scoped findings: %+v, %v, fixed=%+v", got, err, fixed)
	}
}

func TestStoredProjectionPrivacy(t *testing.T) {
	status, child := storedPublication(false), storedPublication(false)
	child.api.ConfigMap = &machineConfigMap{Key: "message", When: "Live"}
	child.api.Phases = nil
	fixed := []Issue{{Reason: "SINK_CHANGED", Field: "projection"}}
	withPhase := strings.TrimSuffix(storedJSON, "}") + `,"status":{"phase":"Live"}}`
	withValue := strings.Replace(storedJSON, `"events":"AP"`, `"events":"`+strings.Repeat("A", machineLimit)+`","value":"private-value"`, 1)
	withValue = strings.Replace(withValue, `"name":`, `"annotations":{"private-key":"private-note"},"name":`, 1)
	for _, tc := range []struct {
		data     string
		from, to *boundMachine
	}{
		{withPhase, status, child}, {withValue, child, status}, {strings.Replace(withValue, "private-value", "", 1), child, status},
	} {
		got, err := checkStored([]byte(tc.data), tc.from, tc.to, fixed)
		if err != nil || len(got.Findings) != 1 || !reflect.DeepEqual(got.Findings[0].Issues, fixed) {
			t.Fatalf("sink change: %+v, %v", got, err)
		}
		out, err := json.Marshal(got)
		if err != nil || strings.Contains(string(out), "private-") {
			t.Fatalf("unexpected snapshot disclosure: %s, %v", out, err)
		}
	}
	for _, data := range []string{storedJSON, strings.Replace(withValue, `"private-value"`, `123`, 1),
		strings.Replace(withValue, `"private-key"`, `"private-key":"x","private-key"`, 1),
		strings.TrimSuffix(withValue, "}") + `,"status":{}}`} {
		if got, err := checkStored([]byte(data), child, status, fixed); err == nil || got != nil || strings.Contains(err.Error(), "private-") {
			t.Fatalf("invalid child snapshot returned %+v, %v", got, err)
		}
	}
}

func TestStoredRejectsInvalidSourceWithoutPartialReport(t *testing.T) {
	from, to := storedPublication(true), storedPublication(false)
	replace := func(old, new string) string { return strings.Replace(storedJSON, old, new, 1) }
	list := func(items string) string { return `{"apiVersion":"v1","kind":"List","items":[` + items + `]}` }
	bad := []string{
		"", "kind: Publication", "null", `{}`, `[]`, storedJSON + storedJSON,
		`{"apiVersion":"v1","kind":"List"}`, `{"apiVersion":"v1","kind":"PublicationList","items":[]}`,
		`{"apiVersion":"machines.go4t.dev/v1","kind":"OtherList","items":[]}`,
		`{"apiVersion":"v1","kind":"List","spec":{},"items":[]}`, list(list("")), list(storedJSON + "," + storedJSON),
		list(replace("AP", "R") + "," + strings.Replace(replace("Publication", "Other"), "release.1", "release.2", 1)),
		replace("machines.go4t.dev/v1", "v1"), replace(`"namespace":"test",`, ""), replace("test", "a.b"),
		replace("release.1", ""), replace("release.1", "a/b"), replace(`"name":`, `"name":"other","name":`),
		replace(`"spec":{"events":"AP"}`, `"status":{}`), replace(`"events":`, `"unknown":true,"events":`),
		replace(`"events"`, `"Events"`), replace(`"events"`, `"events":"R","\u0065vents"`),
		replace(`"events":"AP"`, ""), replace(`"AP"`, "null"), replace(`"AP"`, `[]`), replace("AP", "ARX"),
		replace("AP", strings.Repeat("A", machineLimit+1)), replace(`"AP"`, `"AP","value":"private-value"`),
		replace(`"spec":`, `"status":{"phase":"unknown"},"spec":`), replace(`"spec":`, `"status":{"phase":null},"spec":`),
		replace(`"spec":`, `"status":{"other":true},"spec":`), replace(`"spec":`, `"status":"Live","spec":`),
	}
	for i, data := range bad {
		if got, err := checkStored([]byte(data), from, to, nil); err == nil || got != nil || strings.Contains(err.Error(), "private-") {
			t.Errorf("invalid snapshot %d returned %+v, %v", i, got, err)
		}
	}
}
