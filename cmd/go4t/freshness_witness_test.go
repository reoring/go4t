package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/freshness"
	"github.com/reoring/go4t/verify"
)

const witnessPolicySource = `package timer
type World = World{tick: Int, cut: Int, enabled: Bool, owner: String} deriving Eq, Debug
func reached(w World) Bool { w.tick >= w.cut }
func advance(a World, b World) Bool {
  a.enabled && b.enabled && a.owner != "" && a.owner == b.owner && a.cut == b.cut && a.tick <= b.tick
}
//go4t:stable !reached under advance
`

func witnessPolicy(t *testing.T) (*freshness.Policy, freshness.Obligation) {
	t.Helper()
	p, err := freshness.Parse(witnessPolicySource)
	if err != nil {
		t.Fatal(err)
	}
	return p, p.Stable[0]
}

func TestStabilityWitnessSearch(t *testing.T) {
	p, o := witnessPolicy(t)
	r, err := stabilityWitness(p, o, nil, 10*time.Second)
	if err != nil || r.Verdict != verify.Counterexample || r.Want != true || r.Got != false || len(r.Inputs) != 2 {
		t.Fatalf("missing violating pair: %+v, %v", r, err)
	}
	var pair [2]struct {
		Tick, Cut int64
		Enabled   bool
		Owner     string
	}
	data, err := json.Marshal(r.Inputs)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &pair); err != nil {
		t.Fatal(err)
	}
	a, b := pair[0], pair[1]
	if a.Tick != a.Cut-1 || b.Tick != a.Cut || b.Cut != a.Cut || !a.Enabled || !b.Enabled || a.Owner == "" || b.Owner != a.Owner {
		t.Fatalf("not a one-tick crossing under advance: %s", data)
	}
	o.Fact.Negated = false
	r, err = stabilityWitness(p, o, nil, 10*time.Second)
	if err != nil || r.Verdict != verify.Unknown || r.Checked == 0 || len(r.Inputs) != 0 {
		t.Fatalf("a finite miss cannot prove stability: %+v, %v", r, err)
	}
}

func TestStabilityWitnessReplay(t *testing.T) {
	p, o := witnessPolicy(t)
	old := json.RawMessage(`{"Tick":9223372036854775806,"Cut":9223372036854775807,"Enabled":true,"Owner":"\ud800\udc00"}`)
	next := json.RawMessage(`{"Owner":"\ud800\udc00","Enabled":true,"Cut":9223372036854775807,"Tick":9223372036854775807}`)
	other := json.RawMessage(`{"Tick":9223372036854775807,"Cut":9223372036854775807,"Enabled":true,"Owner":"another"}`)
	for _, tc := range []struct {
		name string
		a, b json.RawMessage
		want verify.Verdict
	}{
		{"crossing", old, next, verify.Counterexample},
		{"false premise", next, next, verify.Tested},
		{"unrelated Worlds", old, other, verify.Tested},
		{"still valid", old, old, verify.Tested},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := stabilityWitness(p, o, []json.RawMessage{tc.a, tc.b}, 10*time.Second)
			if err != nil || r.Verdict != tc.want || r.Checked != 1 {
				t.Fatalf("expected %s: %+v, %v", tc.want, r, err)
			}
			if tc.want == verify.Counterexample {
				if len(r.Inputs) != 2 {
					t.Fatalf("missing replay inputs: %+v", r)
				}
				a, b := r.Inputs[0].(map[string]any), r.Inputs[1].(map[string]any)
				if a["Tick"] != json.Number("9223372036854775806") || b["Tick"] != json.Number("9223372036854775807") || a["Owner"] != "\U00010000" {
					t.Fatalf("lossy replay: %+v", r.Inputs)
				}
			}
		})
	}
}

func TestStabilityRejectInvalidReplay(t *testing.T) {
	p, o := witnessPolicy(t)
	for _, n := range []int{0, 1, 3} {
		if _, err := stabilityWitness(p, o, make([]json.RawMessage, n), time.Second); err == nil {
			t.Errorf("accepted %d replay inputs", n)
		}
	}
	inputs := []json.RawMessage{
		json.RawMessage(`{"Tick":0,"Cut":1,"Enabled":true,"Owner":"a"}`),
		json.RawMessage(`{"Tick":1,"Cut":1,"Enabled":true,"Owner":"a","Owner":"b"}`),
	}
	if _, err := stabilityWitness(p, o, inputs, time.Second); err == nil || !strings.Contains(err.Error(), "duplicate World field") {
		t.Fatalf("duplicate second World field: %v", err)
	}
	fields := map[string]string{"Tick": "int64", "Enabled": "bool", "Owner": "string"}
	for _, raw := range []string{
		`null`, `[]`, `{`, `{"Tick":1,"Enabled":true,"Owner":""} {}`,
		`{"Enabled":true,"Owner":""}`,
		`{"Tick":1,"Enabled":true,"Owner":"","Extra":1}`,
		`{"tick":1,"Enabled":true,"Owner":""}`,
		`{"Tick":1,"\u0054ick":2,"Enabled":true,"Owner":""}`,
		`{"Tick":null,"Enabled":true,"Owner":""}`,
		`{"Tick":9223372036854775808,"Enabled":true,"Owner":""}`,
		`{"Tick":1.5,"Enabled":true,"Owner":""}`,
		`{"Tick":"1","Enabled":true,"Owner":""}`,
		`{"Tick":1,"Enabled":1,"Owner":""}`,
		`{"Tick":1,"Enabled":true,"Owner":false}`,
		`{"Tick":1,"Enabled":true,"Owner":"\ud800"}`,
		`{"Tick":1,"Enabled":true,"Owner":"` + "\xff" + `"}`,
	} {
		var b strings.Builder
		if err := writeWorldFields(&b, fields, json.RawMessage(raw)); err == nil {
			t.Errorf("accepted invalid World %q", raw)
		}
	}
}
