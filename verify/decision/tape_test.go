package decision

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"
	"testing"
)

func TestStrictReplayIdentity(t *testing.T) {
	type input struct {
		Actor, Constructor string
		Tag, Payload       uint64
	}
	draw := func(tape *Tape, generate bool) (input, error) {
		actors := []string{"actor/A", "actor/B", "actor/C"}
		actor, err := tape.Choose("ready", actors)
		if err != nil {
			return input{}, err
		}
		constructors := []string{"Debit", "Retry"}
		kind, err := tape.Choose("request", constructors)
		if err != nil {
			return input{}, err
		}
		tag, err := tape.Bits("tag", 5)
		if err != nil {
			return input{}, err
		}
		payload, err := tape.Input("amount", "float64", 64, func() uint64 {
			if !generate {
				t.Fatal("strict mode sampled a replacement")
			}
			return math.Float64bits(math.Float64frombits(0x7ff8000000000001))
		})
		if err != nil {
			return input{}, err
		}
		return input{actors[actor], constructors[kind], tag, payload}, tape.Finish()
	}
	gen := Generate(42, func(_ string, choices []string) int { return 1 })
	want, err := draw(gen, true)
	if err != nil || want.Actor != "actor/B" || want.Constructor != "Retry" || want.Payload != 0x7ff8000000000001 || want.Tag >= 32 {
		t.Fatalf("generated %+v: %v", want, err)
	}
	encoded, err := json.Marshal(gen.Entries())
	if err != nil {
		t.Fatal(err)
	}
	var saved []Choice
	if err := json.Unmarshal(encoded, &saved); err != nil {
		t.Fatal(err)
	}
	strict := Strict(saved)
	saved[0].Options[1] = "actor/D"
	if got, err := draw(strict, false); err != nil || got != want {
		t.Fatalf("strict=%+v want %+v: %v", got, want, err)
	}
	mutations := map[string]func([]Choice) []Choice{
		"replacement":           func(c []Choice) []Choice { c[0].Options[1] = "actor/D"; return c },
		"deletion":              func(c []Choice) []Choice { c[0].Options = c[0].Options[:2]; return c },
		"reordered constructor": func(c []Choice) []Choice { slices.Reverse(c[1].Options); return c },
		"range":                 func(c []Choice) []Choice { c[0].Value = 3; return c },
		"width":                 func(c []Choice) []Choice { c[2].Width = 6; return c },
		"out of range bits":     func(c []Choice) []Choice { c[2].Value = 32; return c },
		"type":                  func(c []Choice) []Choice { c[3].Kind = "int64"; return c },
		"site":                  func(c []Choice) []Choice { c[3].Site = "fee"; return c },
		"truncated":             func(c []Choice) []Choice { return c[:3] },
		"surplus":               func(c []Choice) []Choice { return append(c, c[3]) },
	}
	for name, change := range mutations {
		s := Strict(change(gen.Entries()))
		if _, err := draw(s, false); !errors.Is(err, ErrDrift) || !errors.Is(s.Finish(), ErrDrift) {
			t.Fatalf("accepted drift: %s, %v", name, err)
		}
	}
	for _, options := range [][]string{nil, {""}, {"a", "a"}} {
		if _, err := Generate(1, nil).Choose("ambiguous", options); !errors.Is(err, ErrDrift) {
			t.Fatalf("accepted %q", options)
		}
	}
	for _, seed := range []uint64{0, 1, 42, math.MaxUint64} {
		a, b := Generate(seed, nil), Generate(seed, nil)
		x, xe := draw(a, true)
		y, ye := draw(b, true)
		if xe != nil || ye != nil || x != y || !reflect.DeepEqual(a.Entries(), b.Entries()) {
			t.Fatalf("seed %d: %v/%v %v/%v", seed, x, y, xe, ye)
		}
	}
	t.Logf("%d choices, %d rejected replay drifts, four independent seed pairs; exact NaN payload %#x", len(saved), len(mutations), want.Payload)
}

func TestWitnessSubjectAndProtocol(t *testing.T) {
	labels := []string{"send", "reply"}
	recorded := Generate(3, nil)
	if i, err := recorded.Select("next", labels, func() int { return 1 }); err != nil || i != 1 {
		t.Fatal(i, err)
	}
	w := Witness{Subject: "build:a", Protocol: "v1", Choices: recorded.Entries()}
	labels[1] = "crash"
	if _, err := w.Replay("build:b", "v1"); !errors.Is(err, ErrDrift) {
		t.Fatal("changed subject")
	}
	if _, err := w.Retest("build:b", "v2"); !errors.Is(err, ErrDrift) {
		t.Fatal("changed protocol")
	}
	if _, err := w.Retest("build:a", "v1"); !errors.Is(err, ErrDrift) {
		t.Fatal("not a different build")
	}
	for _, open := range []func() (*Tape, error){func() (*Tape, error) { return w.Replay("build:a", "v1") }, func() (*Tape, error) { return w.Retest("build:b", "v1") }} {
		tape, err := open()
		if err != nil {
			t.Fatal(err)
		}
		if i, err := tape.Select("next", []string{"send", "reply"}, nil); err != nil || i != 1 || tape.Finish() != nil {
			t.Fatalf("bad retest %d: %v", i, err)
		}
	}
}
