package release_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"example.org/consumer/model"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
)

// Preserve the previous experiment's seven evidence paths.
func profile(c candidate) string {
	old := map[candidate]string{
		{model.LockMutable, false, model.GuardBlind}:      "raw",
		{model.LockImmutable, false, model.GuardBlind}:    "immutable",
		{model.LockMutable, true, model.GuardBlind}:       "reserved",
		{model.LockImmutable, true, model.GuardBlind}:     "installed",
		{model.LockImmutable, true, model.GuardLiveOnly}:  "live-only",
		{model.LockMutable, false, model.GuardSameGrant}:  "epoch-only",
		{model.LockImmutable, true, model.GuardSameGrant}: "fenced",
	}
	if name, ok := old[c]; ok {
		return name
	}
	return fmt.Sprintf("%s-%t-%s", c.Lock, c.Reserve, c.Guard)
}

func checkDiscovery(t *testing.T, name string, d *discovery, choices []candidate, reference map[candidate]reach.Report, want model.Lock) {
	t.Helper()
	if len(d.Trials) != len(choices) || d.Closures >= len(choices) {
		t.Fatalf("%s: incomplete search or no pruning", name)
	}
	var valid []string
	for i, c := range choices {
		row := d.Trials[i]
		r, ok := reference[c]
		if !ok || row.Contract != c.String() || (row.Closure == nil) == (row.RejectedBy == nil) {
			t.Fatalf("%s missing decision for %s", name, c)
		}
		if row.Closure != nil {
			if !reflect.DeepEqual(*row.Closure, r) {
				t.Fatalf("%s closure differs from CLI for %s: %+v / %+v", name, c, *row.Closure, r)
			}
		} else if r.Sites[row.RejectedBy.Site].Status != reach.Violated || r.Success() {
			t.Fatalf("%s incorrectly excluded %s by %v", name, c, row.RejectedBy)
		}
		if r.Success() {
			valid = append(valid, c.String())
		}
	}
	least := candidate{Lock: want, Reserve: true, Guard: model.GuardSameGrant}
	if !slices.Equal(valid, d.Valid) || !slices.Equal(d.Minimal, []string{least.String()}) {
		t.Fatalf("%s: CLI=%v search=%v minimal=%v", name, valid, d.Valid, d.Minimal)
	}
	// Save concrete counterexamples to each immediate weakening. This is
	// explanatory evidence; all weaker combinations were checked above.
	weak := map[string]reach.Witness{}
	for site, c := range map[string]candidate{
		"wrongArtifact": {model.LockMutable, true, model.GuardSameGrant},
		"stranded":      {want, false, model.GuardSameGrant},
		"staleCommit":   {want, true, model.GuardLiveOnly},
	} {
		r := reference[c].Sites["unreachable "+site]
		if r.Status != reach.Violated || r.Witness == nil {
			t.Fatalf("%s lacks necessity witness for %s", name, site)
		}
		weak[c.String()] = *r.Witness
	}
	data, err := json.MarshalIndent(struct {
		*discovery
		Weakenings map[string]reach.Witness `json:"weakenings"`
	}{d, weak}, "", "  ")
	must(t, err)
	must(t, os.WriteFile("evidence/"+name+".json", append(data, '\n'), 0600))
	t.Logf("%s: %d candidates, %d full searches, %d replays, %d learned, valid=%v minimal=%v", name, len(choices), d.Closures, d.Replays, len(d.Learned), d.Valid, d.Minimal)
}

func TestDiscoveryBounds(t *testing.T) {
	choices := catalogue(false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if d, err := discover(ctx, choices, verify.Limits{Depth: -1}); d != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v %v", d, err)
	}
	if d, err := discover(t.Context(), choices, verify.Limits{States: 1, Depth: -1}); d != nil || err == nil || !strings.Contains(err.Error(), "BOUNDED") {
		t.Fatalf("cutoff: %v %v", d, err)
	}
	withoutFence := slices.DeleteFunc(choices, func(c candidate) bool { return c.Guard == model.GuardSameGrant })
	d, err := discover(t.Context(), withoutFence, verify.Limits{Depth: -1, States: 100000})
	must(t, err)
	if len(d.Trials) != 8 || len(d.Valid) != 0 || len(d.Minimal) != 0 {
		t.Fatalf("unexpected solution without fencing: %v", d.Valid)
	}
	t.Log("no solution in the eight original contracts without SameGrant; interruption and bounds produce no answer")
}

func TestEditableBeforeApproval(t *testing.T) {
	// Exhibit strictness, not just a different name for the same contract.
	for _, lock := range []model.Lock{model.LockWhileApproved, model.LockImmutable} {
		c := model.Contract{Lock: lock, Reserve: true, Guard: model.GuardSameGrant}
		s := model.Initial()
		drive := func(events ...model.Event) {
			for _, e := range events {
				s = model.Advance(s, e, c)
				if !model.Safe(s) {
					t.Fatalf("unsafe at %s", e)
				}
			}
		}
		drive(model.EventReplace, model.EventApprove, model.EventReplace, model.EventPublish, model.EventReplace, model.EventObserve, model.EventSend, model.EventCommit)
		want := model.ArtifactX
		if lock == model.LockWhileApproved {
			want = model.ArtifactY
		}
		if !model.Published(s) || s.Child != want || s.Approval != want || s.Artifact != want {
			t.Fatalf("%s: %+v", lock, s)
		}
		drive(model.EventWithdraw, model.EventReplace, model.EventRemove, model.EventApprove, model.EventPublish, model.EventObserve, model.EventSend, model.EventCommit)
		if !model.Republished(s) || s.Child != model.ArtifactX || s.Approval != model.ArtifactX {
			t.Fatalf("%s reapproval: %+v", lock, s)
		}
		t.Logf("%s: first approved delivery %s, after withdrawal and fresh approval %s", lock, want, s.Child)
	}
}
