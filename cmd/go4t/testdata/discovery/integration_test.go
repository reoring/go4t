package discovery

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/driver"
)

// Search the small repair language of single-field +/-1 edits. An edit is
// proposed only if it restores every baseline change equation at this event.
// That test alone says nothing about the intended semantics of a retry.
func repairs(m model, event int, laws []vector) []model {
	var result []model
	for field := range m.fields {
		for _, change := range []int64{-1, 1} {
			delta := slices.Clone(m.deltas[event])
			delta[field] += change
			restored := true
			for _, c := range laws {
				if dot(c, delta) != 0 {
					restored = false
					break
				}
			}
			if restored {
				next := m
				next.deltas = slices.Clone(m.deltas)
				next.deltas[event] = delta
				result = append(result, next)
			}
		}
	}
	return result
}

func TestDiscoveryToRepair(t *testing.T) {
	old, faulty := requests(false), requests(true)
	laws := generators(linear(old))
	if len(laws) != 1 || !slices.Equal(laws[0], vector{1, -1, -1, -1}) {
		t.Fatalf("unexpected baseline generators: %v", laws)
	}
	c := laws[0]
	artifact := old.certificate(c)
	if err := validate(t, old, c, artifact); err != nil {
		t.Fatal(err)
	}
	t.Logf("requests.gt base64=%s", base64.StdEncoding.EncodeToString([]byte(artifact)))
	if err := validate(t, faulty, c, faulty.certificate(c)); err == nil {
		t.Fatal("mutant passed original law")
	}
	status, trace := compareLaw(old, faulty, c)
	if status != "LOST" || !slices.Equal(trace, []string{"Retry"}) {
		t.Fatalf("expected first reachable violation, got %s %v", status, trace)
	}
	if !slices.ContainsFunc(flows(faulty), func(v vector) bool { return slices.Equal(v, c) }) {
		t.Fatal("sparse flow search failed to recover lost observation")
	}
	event := slices.Index(faulty.events, trace[0])
	if drift := dot(c, faulty.deltas[event]); drift != -1 {
		t.Fatalf("wrong drift %d", drift)
	}
	candidates := repairs(faulty, event, laws)
	if len(candidates) != 4 {
		t.Fatalf("got %d balanced edits", len(candidates))
	}
	// Independent scenario requirement: retrying a completed operation must
	// not change any count. No knowledge of this contract entered discovery.
	var accepted []model
	for _, next := range candidates {
		if err := validate(t, next, c, next.certificate(c)); err != nil {
			t.Fatal(err)
		}
		if status, _ := compareLaw(old, next, c); status != "PRESERVED" {
			t.Fatal(status)
		}
		identity := "law retryIsIdle(s State) { step(s, Retry) == s } proof { refl }\n"
		out, code := checkGT(t, next.source()+identity)
		if code == 0 {
			accepted = append(accepted, next)
		} else if !strings.Contains(out, "law retryIsIdle: stuck normal forms differ") {
			t.Fatalf("unexpected rejection: %s", out)
		}
		t.Logf("Retry delta=%v: balance proved, retry identity=%t", next.deltas[event], code == 0)
	}
	if len(accepted) != 1 {
		t.Fatalf("expected exactly one identity repair, got %d", len(accepted))
	}
	replayDiscovery(t, faulty, accepted[0], c)
	t.Logf("baseline=%v; first violation=%v; drift=-1; repaired law and retry identity rechecked", c, trace)
}

// Check the emitted implementation, not just the table used in discovery.
func replayDiscovery(t *testing.T, broken, repaired model, c vector) {
	t.Helper()
	mod, err := driver.PrepareBuildModule("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mod.Close)
	for _, item := range []struct {
		pkg string
		m   model
	}{{"broken", broken}, {"fixed", repaired}} {
		file := filepath.Join(t.TempDir(), "model.gt")
		if err := driver.WriteNew(file, []byte(item.m.source()+item.m.observation(c))); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(cli, "build", "--emit-go", filepath.Join(mod.Dir, item.pkg), "--package", item.pkg, file)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("emit %s: %v: %s", item.pkg, err, out)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := mod.Build(ctx, discoveryReplay); err != nil {
		t.Fatal(err)
	}
	var got [][2]int64
	if err := mod.RunJSON(ctx, 5*time.Second, nil, &got); err != nil {
		t.Fatal(err)
	}
	want := [][2]int64{{0, 0}, {-1, 0}, {0, 0}, {0, 0}, {0, 0}, {-1, 0}, {-2, 0}}
	if !slices.Equal(got, want) {
		t.Fatalf("compiled replay: %v, want %v", got, want)
	}
	t.Logf("compiled Go [broken,fixed] for Retry and Issue,Complete,Retry,Retry: %v", got)
}

const discoveryReplay = `package main
import (
 "encoding/json"
 "os"
 b "go4trun/broken"
 f "go4trun/fixed"
)
func main() {
 var trace [][2]int64
 for _, events := range [][]b.Event{{b.EventRetry}, {b.EventIssue,b.EventComplete,b.EventRetry,b.EventRetry}} {
  x,y := b.Initial(), f.Initial()
  record := func(){ trace=append(trace,[2]int64{b.Measure(x), f.Measure(y)}) }
  record()
  mapping := map[b.Event]f.Event{b.EventRetry:f.EventRetry,b.EventIssue:f.EventIssue,b.EventComplete:f.EventComplete}
  for _,e := range events {
   x,y=b.Step(x,e),f.Step(y,mapping[e]); record()
  }
 }
 if err := json.NewEncoder(os.Stdout).Encode(trace); err != nil { panic(err) }
}`

func TestDiscoveryMissIsNotLoss(t *testing.T) {
	old := model{[]string{"a", "b"}, vector{0, 1}, []string{"Move", "Stay"}, []vector{{math.MinInt64, -1}, {0, 0}}}
	laws := linear(old)
	if len(laws) != 1 || !slices.Equal(laws[0], vector{1, math.MinInt64}) {
		t.Fatalf("lost representable boundary direction: %v", laws)
	}
	linearCheck(t, old, laws[0])
	next := old
	next.deltas = []vector{{math.MinInt64, 1}, {0, 0}}
	if got := linear(next); len(got) != 0 {
		t.Fatalf("canonical [1, 2^63] must not be truncated: %v", got)
	}
	linearCheck(t, next, laws[0])
	if status, trace := compareLaw(old, next, laws[0]); status != "PRESERVED" || len(trace) != 0 {
		t.Fatalf("discovery miss misclassified as regression: %s %v", status, trace)
	}
	t.Log("canonical integral direction no longer fits int64; old wrapping law still checks")
}

func TestRenamedNoisyBaseline(t *testing.T) {
	// Shift the order, introduce independently moving counters and cross
	// the signed boundary. The original field names are absent throughout.
	m := model{
		fields: []string{"a", "b", "c", "d", "u", "v"},
		start:  vector{7, 1<<63 - 1, 3, -4, 9, -2},
		events: []string{"One", "Two", "Three", "Four", "Five"},
		deltas: []vector{{0, 1, 0, 1, 1, 0}, {1, 0, 0, -1, 0, 1}, {0, 0, 1, -1, 0, 0}, {0, 0, 0, 0, 1, 0}, {0, 0, 0, 0, 0, 1}},
	}
	cs := linear(m)
	if len(cs) != 1 || !slices.Equal(cs[0], vector{1, -1, 1, 1, 0, 0}) {
		t.Fatalf("noise or name dependence: %v", cs)
	}
	c := cs[0]
	if err := validate(t, m, c, m.certificate(c)); err != nil {
		t.Fatal(err)
	}
	wrap := fmt.Sprintf("law wrapped() { step(initial(), One).b == %s } proof { refl }\n", literal(-1<<63))
	if out, code := checkGT(t, m.source()+wrap); code != 0 {
		t.Fatal(out)
	}
	t.Logf("renamed law %v; level %d; signed wrap confirmed", c, dot(c, m.start))
}
