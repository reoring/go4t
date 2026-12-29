package population

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestLoadPopulationFixtures(t *testing.T) {
	for _, tc := range []struct {
		file, name, shared, worker string
		counts                     [2]int
		predicates                 [3]string
	}{
		{"writers", "Writers", "bool", "enum", [2]int{2, 3}, [3]string{"", "", "exclusive"}},
		{"delivery", "Delivery", "enum", "record", [2]int{1, 16}, [3]string{"", "safe", ""}},
		{"seal", "Sealing", "record", "bool", [2]int{8, 2}, [3]string{"consistent", "accounted", "protectedPair"}},
		{"directed", "Directed", "enum", "enum", [2]int{3, 3}, [3]string{"", "", "edge"}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			file := tc.file + ".gt"
			source, err := os.ReadFile("../../cmd/go4t/testdata/populations/" + file)
			if err != nil {
				t.Fatal(err)
			}
			s, err := Load(Request{Files: map[string][]byte{file: source}, Name: tc.name})
			if err != nil {
				t.Fatal(err)
			}
			if s.Shared.Kind != tc.shared || s.Worker.Kind != tc.worker || [2]int{s.Shared.Count(), s.Worker.Count()} != tc.counts ||
				[3]string{s.Global, s.Local, s.Pair} != tc.predicates || s.Step != "step" {
				t.Fatalf("wrong profile: %+v", s.Model)
			}
		})
	}
}

const loaderPlan = `package gate
//go4t:population Gate
//go4t:shared Flags
//go4t:participant Option
//go4t:transition advance
//go4t:effect head
`

const loaderModel = `package gate
type Flags = View{ready: Bool}
type Option = Only
type Event = None | Some
alias G = Flags
alias W = Option
alias Next = (G, W)
func initialShared() Flags { View(false) }
func initialWorker() W { Only }
func advance(g G, a W, e Event) Next { (g, a) }
func head(g Flags, a Option, e Event) Bool { !g.ready }
func pairOk(g G, a W, b W) Bool { true }
func localOk(g G, a W) Bool { true }
func globalOk(g G) Bool { true }
func note() String { "//go4t:pair ignored" }
`

func loaderRequest() Request {
	return Request{Files: map[string][]byte{"z.gt": []byte(loaderModel), "a.gt": []byte(loaderPlan)}, Name: "Gate", Tool: "compiler"}
}

func TestLoadPopulationBinding(t *testing.T) {
	load := func(req Request) *System {
		t.Helper()
		s, err := Load(req)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	req := loaderRequest()
	req.Candidates = []string{"pairOk", "globalOk", "localOk"}
	s := load(req)
	if s.Shared.Constructor != "View" || !slices.Equal(s.Shared.Fields, []string{"ready"}) || s.Worker.Name != "Option" ||
		!slices.Equal(s.Worker.Variants, []string{"Only"}) || !slices.Equal(s.Events, []string{"None", "Some"}) ||
		s.Effect != "head" || s.Pair != "" || !slices.Equal(s.Extra, []Predicate{{"pairOk", 2}, {"globalOk", 0}, {"localOk", 1}}) {
		t.Fatalf("lost source names, ordinal order or helper roles: %+v", s.Model)
	}
	files := s.Modules[len(s.Modules)-1].Files
	req.Files["z.gt"][0] = 'X'
	if len(files) != 2 || files[0].Name != "a.gt" || files[1].Name != "z.gt" || files[1].Source != loaderModel || s.ProofFile <= files[1].Name {
		t.Fatal("model was not frozen in standalone check order")
	}
	req = loaderRequest()
	req.Automatic, req.States, req.Pairs = true, 10, 42
	if load(req).Subject != s.Subject {
		t.Fatal("diagnostic options changed the subject")
	}
	req.Tool = "other compiler"
	if load(req).Subject == s.Subject {
		t.Fatal("changed compiler retained the subject")
	}
	req = loaderRequest()
	req.Files["z.gt"] = []byte(loaderModel + "\n")
	if load(req).Subject == s.Subject {
		t.Fatal("changed source bytes retained the subject")
	}
}

func TestLoadRejectsPopulationPlans(t *testing.T) {
	for _, tc := range []struct{ old, replacement, want string }{
		{"gate\n//go4t:", "gate //go4t:", "standalone"},
		{"population Gate", "population Other", "Gate"},
		{"population Gate", "population _", "invalid"},
		{"population Gate", "population Gate extra", "invalid"},
		{"population Gate", "population Gate\n//go4t:population Gate", "duplicate"},
		{"//go4t:population Gate\n", "", "before"},
		{"//go4t:participant Option", "", "participant"},
		{"//go4t:transition advance", "", "transition"},
		{"//go4t:effect head", "", "predicate"},
		{"effect head", "effect head\n//go4t:effect head", "duplicate"},
		{"effect head", "effect head\n//go4t:assume globalOk", "unknown"},
		{"effect head", "effect head()", "head()"},
	} {
		req := loaderRequest()
		req.Files["a.gt"] = []byte(strings.Replace(loaderPlan, tc.old, tc.replacement, 1))
		if s, err := Load(req); s != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q -> %q: expected %q, got %v", tc.old, tc.replacement, tc.want, err)
		}
	}
	req := loaderRequest()
	req.Files["z.gt"] = []byte(loaderModel + "//go4t:global globalOk\n")
	if _, err := Load(req); err == nil || !strings.Contains(err.Error(), "a.gt") {
		t.Fatalf("split directives: %v", err)
	}
}

func TestLoadRejectsIneligiblePopulation(t *testing.T) {
	for _, tc := range []struct{ old, replacement string }{
		{"package gate", "package gate\nimport \"other\""},
		{"type Event = None", "type Event = None(Bool)"},
		{"View{ready: Bool}", "View{ready: Bool} | Hidden{ready: Bool}"},
		{"Option = Only", "Option = Only | Payload(Bool)"},
		{"initialWorker()", "initialWorker(g G)"},
		{"initialWorker() W { Only }", "initialWorker() Bool { false }"},
		{"advance(g G, a W, e Event)", "advance(g G, a W, e W)"},
		{"Next { (g, a) }", "(W, G) { (a, g) }"},
		{"Next { (g, a) }", "(G, W, W) { (g, a, a) }"},
		{"Next { (g, a) }", "G { g }"},
		{"head(g Flags, a Option, e Event)", "head(g Flags, a Option, e W)"},
		{"!g.ready", "loop(g) }\nfunc loop(g G) Bool { loop(g)"},
		{"!g.ready", "id(g.ready) }\nfunc id[T](x T) T { x"},
	} {
		req := loaderRequest()
		req.Files["z.gt"] = []byte(strings.Replace(loaderModel, tc.old, tc.replacement, 1))
		if s, err := Load(req); s != nil || !errors.Is(err, ErrUnsupported) {
			t.Errorf("%q: expected ineligible population, got %v", tc.replacement, err)
		}
	}
	for _, clause := range []string{"global localOk", "local pairOk", "pair head", "effect pairOk", "effect tail"} {
		req := loaderRequest()
		req.Files["a.gt"] = []byte(strings.Replace(loaderPlan, "effect head", clause, 1))
		if _, err := Load(req); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: expected predicate rejection, got %v", clause, err)
		}
	}
	req := loaderRequest()
	req.Files["a.gt"] = []byte(strings.Replace(loaderPlan, "participant Option", "participant W", 1))
	if _, err := Load(req); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("alias without its own ABI used as a domain: %v", err)
	}
}

func TestLoadRejectsNonBoolRecords(t *testing.T) {
	for _, tc := range []struct{ ctor, value string }{
		{"Only(Bool)", "Only(false)"},
		{"Only{n: Int}", "Only(0)"},
		{"Only{_hidden: Bool}", "Only(false)"},
	} {
		req := loaderRequest()
		req.Files["z.gt"] = []byte(strings.NewReplacer(
			"Option = Only", "Option = "+tc.ctor,
			"W { Only }", "W { "+tc.value+" }",
		).Replace(loaderModel))
		if _, err := Load(req); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: expected record rejection, got %v", tc.ctor, err)
		}
	}
}

func TestLoadPopulationRecordWidth(t *testing.T) {
	for _, width := range []int{20, 21} {
		fields := []string{"ready: Bool"}
		for i := 1; i < width; i++ {
			fields = append(fields, fmt.Sprintf("f%d: Bool", i))
		}
		req := loaderRequest()
		req.Files["z.gt"] = []byte(strings.NewReplacer("ready: Bool", strings.Join(fields, ", "), "View(false)", "View(false"+strings.Repeat(", false", width-1)+")").Replace(loaderModel))
		s, err := Load(req)
		if width == 20 && (err != nil || s.Shared.Count() != 1<<20) || width == 21 && !errors.Is(err, ErrUnsupported) {
			t.Errorf("width %d: %v", width, err)
		}
	}
}

func TestLoadPopulationCandidates(t *testing.T) {
	req := loaderRequest()
	req.Files["z.gt"] = []byte(loaderModel + `
func _hidden(g G) Bool { true }
func generic[T](g T) Bool { true }
func wrong(g G, e Event) Bool { true }
func many(g G, a W, b W, c W) Bool { true }
func cycle(g G) Bool { cycle(g) }
`)
	for _, names := range [][]string{{"missing"}, {"globalOk", "globalOk"}, {"_hidden"}, {"head"}, {"generic"}, {"wrong"}, {"many"}, {"note"}, {"cycle"}} {
		req.Candidates = names
		if _, err := Load(req); !errors.Is(err, ErrUnsupported) {
			t.Errorf("expected rejection of candidates %v, got %v", names, err)
		}
	}
}

func TestLoadPopulationIsolation(t *testing.T) {
	for _, file := range []string{"../escape.gt", "sub/model.gt", "not-a-model.go", "different.gt"} {
		req := loaderRequest()
		src := "package gate\n"
		if file == "different.gt" {
			src = "package other\n"
		}
		req.Files[file] = []byte(src)
		if _, err := Load(req); err == nil {
			t.Errorf("accepted out-of-package input %s", file)
		}
	}
	for _, extra := range []string{
		`extern func foreign() Bool = "other".Foreign`,
		`law sampled(g Bool) { g == g } proof { sample(3) }`,
		`alias List = Bool`, `type T = Nil`, `type T = Cons`,
		`type Pop9State = Other`, `type T = Pop9Other`, `alias Pop9W = Bool`,
		`func _pop9Step() Bool { true }`, `let _pop9Result = false`, `law _pop9Safety() { true }`,
	} {
		req := loaderRequest()
		req.Files["other.gt"] = []byte("package gate\n" + extra + "\n")
		if _, err := Load(req); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: expected isolation rejection, got %v", extra, err)
		}
	}
	req := loaderRequest()
	req.Files["other.gt"] = []byte("package gate\nlaw broken() { true == false }\n")
	if _, err := Load(req); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("ignored an invalid original law: %v", err)
	}
}
