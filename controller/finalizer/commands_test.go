//go:build conformancepoc

package finalizer_test

import (
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	poc "github.com/reoring/go4t/cmd/go4t/testdata/conformance"
	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
	a "github.com/reoring/go4t/verify/abstraction"
	c "github.com/reoring/go4t/verify/conformance"
)

func commandsFixture(t *testing.T, r *poc.Reference, suite *c.Suite, pin string) replay.Capability[abstractionCaps] {
	t.Helper()
	// The guard needs private decisions from the separately emitted model.
	// Do not join it to suite rows by number or by projected fields alone.
	if !slices.Equal(suite.Alphabet, r.Events) || len(suite.Rows) != len(r.States) {
		t.Fatal("different reference domains")
	}
	for i, row := range suite.Rows {
		if len(row.Edges) != len(r.Events) {
			t.Fatalf("partial row %d", i)
		}
		for j, edge := range row.Edges {
			if edge.Event != j || edge.To != r.Next[i][j] {
				t.Fatalf("different reference edge %d/%s", i, r.Events[j])
			}
		}
	}
	commands := slices.Sorted(maps.Keys(confSteps))
	words := make(map[string][]string)
	for _, cmd := range commands {
		words[cmd] = strings.Fields(confSteps[cmd].events)
	}
	return replay.Capability[abstractionCaps]{
		SuiteDigest: pin, PlanBuild: "finalizer-commands-v1", Commands: commands,
		Expand: func(row int, q abstractionCaps, cmd string) (abstractionCaps, replay.Expansion, bool) {
			pre := r.States[row]
			if pre.Applying != q.queued || (pre.Receipt == "Closing") != q.pending || pre.Closing || pre.Reply || pre.Plan != "Noop" {
				t.Fatalf("not an implementation boundary: state %d %+v, capability %+v", row, pre, q)
			}
			next, ok := q.take(pre, cmd)
			word, decision := words[cmd], confSteps[cmd].plan
			if !ok || decision != "" && r.States[r.Next[row][slices.Index(r.Events, word[0])]].Plan != decision {
				return q, replay.Expansion{}, false
			}
			want := confExpected(cmd, pre, poc.State{})
			budget := uint64(want.api + want.provider)
			x := replay.Expansion{Events: word, Additional: confEvidence(want), Cost: &budget}
			switch cmd {
			case "lost-apply", "lost-close", "read-error", "stale-uid", "stale-rv", "queue-apply":
				x.Fault = cmd
			}
			return next, x, true
		},
	}
}

func commandsProject(b confBoundary) (c.Observation, error) {
	s := b.state
	cost := uint64(b.api + b.provider)
	o := c.Observation{Cost: &cost, State: c.Fields{
		"owner": s.owner, "receipt": s.receipt, "held": strconv.FormatBool(s.held),
		"database": strconv.FormatBool(s.database), "valid": strconv.FormatBool(s.valid),
		"binding": strconv.FormatBool(s.binding), "queued": strconv.FormatBool(s.queued),
	}}
	for _, call := range b.calls {
		m := c.Mark{Kind: c.Effect, Name: call.op}
		switch call.op {
		case "Primary", "Database", "Current":
			m.Kind = c.Read
		case "Observe":
			m.Kind, m.Name = c.Read, "ObserveProvider"
		case "Apply", "Close":
			m.Name = "Send" + call.op
		}
		o.Marks = append(o.Marks, m)
	}
	o.Marks = append(o.Marks, confEvidence(b)...)
	return o, nil
}

func commandsNoLoss[K comparable](t *testing.T, before, after map[K]bool) {
	t.Helper()
	for k := range before {
		if !after[k] {
			t.Fatalf("omitted baseline edge %+v", k)
		}
	}
}

func TestCommandsFinalizer(t *testing.T) {
	r := poc.LoadFinalizer(t, "../..")
	file, pin := confGenerate(t, r)
	data, err := os.ReadFile(file)
	must(t, err)
	suite, err := replay.DecodeSuite(data, pin)
	must(t, err)
	cap := commandsFixture(t, r, suite, pin)
	var five [][]string
	for _, name := range slices.Sorted(maps.Keys(confScenarios)) {
		five = append(five, confScenarios[name])
	}
	base := confRunAPI(t, file, pin, "finalizer-v1", five)
	if base.Verdict != verify.Tested || base.Coverage.Traversed != 59 || base.Coverage.Matched != 13 {
		t.Fatalf("five scenarios: %+v", base)
	}

	// Retain the original scenarios, two distinct merged histories, and
	// both wire outcomes at a common endpoint with a queued Apply.
	cached := strings.Fields("protect delete close edit release replace")
	stale := strings.Fields("protect delete close release replace edit")
	queued := strings.Fields("protect authorize queue-apply delete")
	cap.Histories = append(slices.Clone(five),
		append(slices.Clone(cached), "stale-uid"), stale,
		strings.Fields("protect delete close edit restart release"),
		strings.Fields("protect delete edit close restart release"),
		append(slices.Clone(queued), "close", "restart", "release", "late-delivery"),
		append(slices.Clone(queued), "lost-close", "restart", "release", "late-delivery"))
	limits := a.Limits{States: 1000, Edges: 2000, Depth: -1, Certificate: 100000, LiftSteps: 10000, Timeout: 15 * time.Second}
	g := replay.GenerateCommands(t.Context(), suite, cap, limits)
	if g.Verdict != verify.Exhaustive || g.Counts.Transitions != 371 || g.Counts.Edges != 329 {
		t.Fatalf("generation: %+v", g)
	}
	rows, paths := g.Plan.Rows(), g.Plan.Paths()
	if len(paths) < len(cap.Histories) || !slices.EqualFunc(paths[:len(cap.Histories)], cap.Histories, slices.Equal[[]string]) {
		t.Fatal("history probes dropped or combined")
	}
	at := func(path []string) replay.CommandRow[abstractionCaps] {
		t.Helper()
		row := rows[0]
		for _, cmd := range path {
			i := slices.IndexFunc(row.Edges, func(e replay.CommandEdge) bool { return e.Command == cmd })
			if i < 0 {
				t.Fatalf("missing command %s on %v", cmd, path)
			}
			row = rows[row.Edges[i].To]
		}
		return row
	}
	allows := func(row replay.CommandRow[abstractionCaps], cmd string) bool {
		return slices.ContainsFunc(row.Edges, func(e replay.CommandEdge) bool { return e.Command == cmd })
	}
	left, right := at(cached), at(stale)
	if left.State != right.State || left.Class == right.Class || !allows(left, "stale-uid") || allows(right, "stale-uid") {
		t.Fatal("a shared model row hid the same-RV UID capability")
	}
	for _, e := range at(queued).Edges {
		switch strings.Join(e.Expansion.Events, " ") {
		case "Submit", "DeliverApply LoseReply", "Observe Submit DeliverClose", "Observe Submit DeliverClose ReceiveReply":
			t.Fatalf("invented unsupported boundary: %+v", e)
		}
	}
	t.Logf("row %d classes %d/%d: stale-uid unavailable after RV change; no standalone Submit, early delivery, atomic Close cut or async overlay on Granted", left.State, left.Class, right.Class)

	// Only the independent control uses PoC E. Neither its graph nor its
	// partition generated the commands or drove the adapter. Lift replays
	// every intermediate event on the emitted model, not the implementation.
	oracle := abstractionProduct(t, r, suite, cap.Commands)
	classes := oracle.minimize()
	before := oracle.lift(t, r, classes, five)
	all := oracle.lift(t, r, classes, paths)
	commandsNoLoss(t, before.product, all.product)
	commandsNoLoss(t, before.quotient, all.quotient)
	commandsNoLoss(t, before.detail, all.detail)
	commandsNoLoss(t, before.direct, all.direct)
	if len(rows) != len(oracle) {
		t.Fatal("product states differ from PoC E")
	}
	for i, origin := range oracle {
		row := rows[i]
		if row.State != origin.point.row || row.Capability != origin.point.cap || row.Class != rows[classes[i]].Class || len(row.Edges) != len(origin.edges) {
			t.Fatalf("product row %d differs from control", i)
		}
		for _, e := range row.Edges {
			old, ok := origin.edges[e.Command]
			if !ok || !all.product[abstractionInput{from: i, cmd: e.Command}] || e.To != old.to || !slices.Equal(e.Expected.Marks, old.marks) || e.Expected.Cost == nil || *e.Expected.Cost != uint64(old.budget) || len(e.Detail) != len(old.detail) {
				t.Fatalf("lost command or mismatched evidence: %d/%s", i, e.Command)
			}
			for j, d := range old.detail {
				if e.Detail[j].From != d.from || e.Detail[j].Event != d.event {
					t.Fatalf("wrong source edge %d/%s/%d", i, e.Command, j)
				}
			}
		}
	}
	plan := replay.Plan[confBoundary]{Test: t.Name(), TargetBuild: "finalizer-v1", AdapterBuild: "wire-v1", PlanBuild: cap.PlanBuild,
		SuiteDigest: pin, Timeout: 15 * time.Second, Commands: cap.Commands, Project: commandsProject}
	got, err := replay.ConformCommands(t.Context(), suite, plan, &confAdapter{t: t}, g.Plan)
	must(t, err)
	cov := got.Coverage
	if got.Outcome != replay.Matched || got.Verdict != verify.Tested || cov.Model != suite.Counts || cov.Traces != len(paths) || cov.Commands != all.commands ||
		got.Executed != all.commands || got.Product != len(all.product) || got.Quotient != len(all.quotient) || got.ExecutedProduct != 371 || got.ExecutedQuotient != 329 ||
		cov.Checkpoints != len(paths)+all.commands || cov.Mapped != len(all.detail) || cov.Traversed != len(all.detail) || cov.Traversed < 440 ||
		cov.Observed != len(all.direct) || cov.Matched != cov.Observed || cov.Matched < 251 {
		t.Fatalf("real command comparison on %v: %+v", paths[got.Trace], got)
	}
	t.Logf("%s: %d/%d product and %d/%d quotient; %d Reconcile passes, %d model events, no intermediate Go observations; %+v", got.Verdict, got.ExecutedProduct, got.Product, got.ExecutedQuotient, got.Quotient, all.passes, all.events, cov)
}
