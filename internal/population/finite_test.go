package population

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/laws"
	engine "github.com/reoring/go4t/verify/population"
)

func TestRoleFixtures(t *testing.T) {
	t.Setenv("PATH", "") // A review bundle must check without a solver.
	for _, tc := range []struct {
		file, name, named string
		h                 engine.Helper
	}{
		{"writers", "Writers", "busyIfWriter", engine.Helper{Arity: 1,
			If: []engine.Atom{{Argument: 1, Name: "Writer", Enum: true, Index: 1}}, Then: engine.Atom{}}},
		{"delivery", "Delivery", "fenced", engine.Helper{Arity: 1,
			If:   []engine.Atom{{Argument: 1, Name: "closed"}, {Argument: 1, Name: "pending", Index: 1}},
			Then: engine.Atom{Argument: 1, Name: "invalidated", Index: 2}}},
		{"seal", "Sealing", "twoCounted", engine.Helper{Arity: 2,
			If: []engine.Atom{{Argument: 1}, {Argument: 2}}, Then: engine.Atom{Name: "multiple", Index: 2}}},
		{"directed", "Directed", "", engine.Helper{}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			src, err := os.ReadFile("../../cmd/go4t/testdata/populations/" + tc.file + ".gt")
			if err != nil {
				t.Fatal(err)
			}
			req := Request{Files: map[string][]byte{"model.gt": src}, Name: tc.name}
			var selections [][]engine.Helper
			if tc.named == "" {
				selections = [][]engine.Helper{nil}
			} else {
				req.Candidates = []string{tc.named}
				selections = [][]engine.Helper{{tc.h}, {{Arity: tc.h.Arity, Function: tc.named}}}
			}
			s, err := Load(req)
			if err != nil {
				t.Fatal(err)
			}
			for _, selected := range selections {
				source, branches, err := planRoles(s, selected)
				if err != nil {
					t.Errorf("%v: %v", selected, err)
					continue
				}
				t.Logf("%v: %d branches", selected, branches)
				file, _, err := compile(s, source)
				if err != nil {
					t.Fatal(err)
				}
				_, p, err := compile(s, string(format.File(file)))
				if err != nil {
					t.Fatal(err)
				}
				independent := make(map[string]bool)
				for name := range p.Laws {
					independent[name] = true
				}
				if ds := laws.CheckIndependent(p, independent); len(ds) != 0 {
					t.Fatal(ds[0])
				}
				if ds := laws.CheckProgram(p); len(ds) != 0 {
					t.Fatal(ds[0])
				}
			}
		})
	}
}

func TestRoleBudgetIsNotARefutation(t *testing.T) {
	var model strings.Builder
	model.WriteString(`package budget
//go4t:population Budget
//go4t:shared Bool
//go4t:participant Bool
//go4t:transition step
//go4t:global closed
//go4t:effect allowed
type Event = Tick
func initialShared() Bool { true }
func initialWorker() Bool { false }
func step(g Bool, a Bool, e Event) (Bool, Bool) { (g, a) }
func closed(g Bool) Bool { !g }
func allowed(g Bool, a Bool, e Event) Bool { work13(g) }
func work0(g Bool) Bool { true }
`)
	for i := 1; i <= 13; i++ {
		fmt.Fprintf(&model, "func work%d(g Bool) Bool { work%d(g) && work%d(g) }\n", i, i-1, i-1)
	}
	s, err := Load(Request{Files: map[string][]byte{"model.gt": []byte(model.String())}, Name: "Budget"})
	if err != nil {
		t.Fatal(err)
	}
	// The bad initializer fails first; the effect independently runs out of fuel.
	source, _, err := planRoles(s, nil)
	if !errors.Is(err, ErrBound) || source != "" || !strings.Contains(err.Error(), "_pop9Allowed") {
		t.Fatalf("expected the exhausted effect obligation, got %v", err)
	}
}

func TestRoleFailureIsNotAProof(t *testing.T) {
	src, err := os.ReadFile("../../cmd/go4t/testdata/populations/writers.gt")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ start, role string }{{"Idle", "_pop9Left"}, {"Writer", "_pop9InitBoth"}} {
		model := strings.Replace(string(src), "Worker { Idle }", "Worker { "+tc.start+" }", 1)
		s, err := Load(Request{Files: map[string][]byte{"model.gt": []byte(model)}, Name: "Writers"})
		if err != nil {
			t.Fatal(err)
		}
		source, _, err := planRoles(s, nil)
		if err == nil || source != "" || errors.Is(err, ErrBound) || !strings.Contains(err.Error(), tc.role) {
			t.Errorf("expected an unproved %s, got %v", tc.role, err)
		}
	}
}
