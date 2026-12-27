package laws

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/types"
)

// Exercise the exported type and erased runtime together: using the ordinary
// go:time Int mirror here would conflate the epoch and zero and wrap year 2500.
func TestDirectBuiltinRuntime(t *testing.T) {
	p := loadSource(t, `package main
import "std/string"
import t "std/timepoint"
func folded(a String, b String) Bool { string.equalFold(a, b) }
func earlier(a t.Instant, b t.Instant) Bool { t.before(a, b) }
func missing(a t.Instant) Bool { t.isZero(a) }
func shifted(a t.Instant, n Int) t.Instant { t.add(a, n) }
func main() IO[Unit] { ioPure(unit()) }
`)
	generated, err := codegen.Generate(p, "core")
	if err != nil {
		t.Fatal(err)
	}
	generated["native_test.go"] = []byte(`package core
import ("strings"; "testing"; "time")
func TestNative(t *testing.T) {
	for _, pair := range [][2]string{{"Σ", "ς"}, {"K", "k"}, {"İ", "i"}, {"ß", "SS"}, {"\xff", "\xfe"}} {
		if Folded(pair[0], pair[1]) != strings.EqualFold(pair[0], pair[1]) {
			t.Errorf("wrong case folding: %q", pair)
		}
	}
	epoch := time.Unix(0, 0).UTC()
	future := time.Date(2500, 2, 3, 4, 5, 6, 7, time.FixedZone("west", -18000))
	if !Missing(time.Time{}) || Missing(epoch) || !Earlier(epoch, future) || Earlier(future, future.UTC()) {
		t.Fatal("lost native instant ordering or zero distinction")
	}
	for _, n := range []int64{-1, 0, 1, 1<<63-1, -1<<63} {
		if got, want := Shifted(future, n), future.Add(time.Duration(n)); got != want {
			t.Errorf("add %d ns: got %v, want %v", n, got, want)
		}
	}
}
`)
	dir := t.TempDir()
	args := []string{"test"}
	for name, source := range generated {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, source, 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "go", args...).CombinedOutput(); err != nil {
		t.Fatalf("native caller: %v\n%s", err, out)
	}
}

func TestDirectBuiltinOpaqueLaws(t *testing.T) {
	p := loadSource(t, `package main
import "std/string"
import t "std/timepoint"
type Window = Window(t.Instant)
func due(a t.Instant, b t.Instant, n Int) Bool {
  if t.isZero(a) { false } else { t.before(t.add(a, n), b) }
}
law observations(a t.Instant, b t.Instant, n Int) {
  due(a, b, n) == (!t.isZero(a) && t.before(t.add(a, n), b))
}
proof observations(a, b, n) { if t.isZero(a) { refl } else { refl } }
law symbolic(s String) { string.equalFold(s, s) == true }
law ordering(a t.Instant) { t.before(a, a) == false }
law addition(a t.Instant) { t.isZero(t.add(a, 0)) == t.isZero(a) }
law split(a t.Instant) { t.isZero(a) == true }
proof split(a) { match a }
law invented(w Window) { true == false }
func main() IO[Unit] { ioPure(unit()) }
`)
	errs := diagnosticsByLaw(t, p)
	if err := errs["observations"]; err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"symbolic": "rt.EqualFold(",
		"ordering": "rt.TimeBefore(",
		"addition": "rt.TimeAdd(",
		"split":    "cannot case-split opaque handle",
		"invented": "counterexample search skipped: no candidates for Window",
	} {
		if err := errs[name]; err == nil || !strings.Contains(err.Msg, want) {
			t.Errorf("%s: got %v, want %q", name, err, want)
		}
	}
}

func TestDirectBuiltinOwners(t *testing.T) {
	p := loadSource(t, `package main
import t "std/timepoint"
extern func equalFold(s String, other String) Bool = "github.com/reoring/go4t/rt".EqualFold
extern func before(a t.Instant, b t.Instant) Bool = "github.com/reoring/go4t/rt".TimeBefore
law clonedFold() { equalFold("Σ", "ς") == true }
law clonedBefore(a t.Instant) { (false && before(a, a)) == false }
func main() IO[Unit] { ioPure(unit()) }
`)
	errs := diagnosticsByLaw(t, p)
	for name, symbol := range map[string]string{"clonedFold": "EqualFold", "clonedBefore": "TimeBefore"} {
		if err := errs[name]; err == nil || !strings.Contains(err.Msg, "law depends on extern github.com/reoring/go4t/rt."+symbol) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Filesystem overrides retain std import paths. Neither an incorrect ABI nor
// a lookalike type declaration is sufficient to register a trusted operation.
func TestDirectBuiltinOverrides(t *testing.T) {
	t.Setenv("GO4T_PATH", "")
	dir := t.TempDir()
	for name, source := range map[string]string{
		"std/string/string.gt": `package string
import "std/list"
extern func join(sep String, xs List[String]) String = "github.com/reoring/go4t/rt".Join
extern func equalFold(a Int, b Int) Bool = "github.com/reoring/go4t/rt".EqualFold
`,
		"std/timepoint/timepoint.gt": `package timepoint
type Instant = _InstantHandle
extern func isZero(a Instant) Bool = "github.com/reoring/go4t/rt".TimeIsZero
`,
		"main.gt": `package main
import "std/string"
import t "std/timepoint"
law wrongType() { string.equalFold(1, 2) == true }
law fakeHandle(a t.Instant) { t.isZero(a) == t.isZero(a) }
func main() IO[Unit] { ioPure(unit()) }
`,
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mods, err := modules.Load([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	p, err := types.Check(mods)
	if err != nil {
		t.Fatal(err)
	}
	errs := diagnosticsByLaw(t, p)
	for _, name := range []string{"wrongType", "fakeHandle"} {
		if err := errs[name]; err == nil || !strings.Contains(err.Msg, "law depends on extern") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDirectInstantIsNotData(t *testing.T) {
	t.Setenv("GO4T_PATH", "")
	for _, tc := range []struct{ expr, want string }{
		{"a == a", "no instance Eq"},
		{"a < a", "no instance Ord"},
		{`debug(a) == ""`, "no instance Debug"},
		{"t.isZero(t._InstantHandle)", "private to module"},
		{"match a { t._InstantHandle => true }", "private to module"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			dir := t.TempDir()
			source := "package main\nimport t \"std/timepoint\"\nfunc inspect(a t.Instant) Bool { " + tc.expr + " }\nfunc main() IO[Unit] { ioPure(unit()) }\n"
			if err := os.WriteFile(filepath.Join(dir, "main.gt"), []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			mods, err := modules.Load([]string{dir})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := types.Check(mods); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}
