package gobridge_test

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/reoring/go4t/internal/gobridge"
)

func TestPrivateRecordRoundTrip(t *testing.T) {
	files := map[string][]byte{
		"types.go": []byte(`package main
	type (
		flag bool
		count int64
		label string
		details struct {
			min, max count
			über flag
			URL label
		}
		go4tRecord1 struct {
			details
			next details
			ready flag
		}
		request = go4tRecord1
	)`),
		"decision.go": []byte(`package main
	var calls int
	func decide(x request, first, second flag, delta count, url label) (out request) {
		calls++
		out = x
		out.details.min += delta
		out.next.max -= delta
		out.ready = first && !second && x.details.über
		out.next.URL = url
		return
	}`),
	}
	bridge, err := gobridge.Source(files, "decide")
	if err != nil {
		t.Fatal(err)
	}
	files["reference.go"] = bridge
	files["main.go"] = []byte(`package main
	func zero[T any](func(T, bool, bool, int64, string) T) (v T) { return }
	func main() {
		x := zero(Go4tReference)
		x.Details.Min, x.Details.Max = -7, 12
		x.Details.Über, x.Details.URL = true, "first"
		x.Next.Min, x.Next.Max = 1, 83
		got := Go4tReference(x, true, false, 4, "last")
		var n int64 = got.Details.Min
		var b bool = got.Ready
		var s string = got.Next.URL
		if calls != 1 || n != -3 || got.Details.Max != 12 || !b || !got.Details.Über ||
			got.Details.URL != "first" || got.Next.Min != 1 || got.Next.Max != 79 || s != "last" {
			panic("wrong argument or result conversion")
		}
	}`)
	dir := t.TempDir()
	for path, data := range files {
		if err := os.WriteFile(filepath.Join(dir, path), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "run", "types.go", "decision.go", "reference.go", "main.go")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run bridge: %v\n%s\n%s", err, out, bridge)
	}
}

func TestReferenceSignatures(t *testing.T) {
	for _, tc := range []struct {
		name, original, use string
	}{
		{"scalars", `func f(bool, int64, string) bool { return true }`,
			`var _ func(bool, int64, string) bool = Go4tReference`},
		{"named", `type id int64; type key id; func f(key) id { return 0 }`,
			`var _ func(int64) int64 = Go4tReference`},
		{"int", `type n int; func f(x int, y n) n { return n(x) + y }`,
			`var _ func(int64, int64) int64 = Go4tReference`},
		{"anonymous", `func f(x struct{ hidden string }) struct{ ok bool } { return struct{ ok bool }{x.hidden != ""} }`,
			`func use[T any, R any](func(T) R) (x T) { return }; var x = use(Go4tReference); var s string = x.Hidden; var b bool = Go4tReference(x).Ok`},
		{"empty", `type unit struct{}; func f() unit { return unit{} }`,
			`var _ = Go4tReference()`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string][]byte{"original.go": []byte("package p\n" + tc.original)}
			bridge, err := gobridge.Source(files, "f")
			if tc.name == "int" && strconv.IntSize != 64 {
				if !errors.Is(err, gobridge.ErrUnsupported) {
					t.Fatalf("lossy int conversion: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			files["reference.go"] = bridge
			files["use.go"] = []byte("package p\n" + tc.use)
			set := token.NewFileSet()
			var parsed []*ast.File
			for path, data := range files {
				f, err := parser.ParseFile(set, path, data, parser.SkipObjectResolution)
				if err != nil {
					t.Fatal(err)
				}
				parsed = append(parsed, f)
			}
			if _, err := new(types.Config).Check("p", set, parsed, nil); err != nil {
				t.Fatalf("type check: %v\n%s", err, bridge)
			}
			if tc.name == "int" {
				narrow := types.Config{Sizes: types.SizesFor("gc", "386")}
				if _, err := narrow.Check("p", set, parsed, nil); err == nil {
					t.Fatal("bridge allowed truncation when rebuilt for a 32-bit target")
				}
			}
		})
	}
}

func TestUnsupportedShapes(t *testing.T) {
	for name, src := range map[string]string{
		"sum":       `type choice interface{ tag() }; func f(choice) bool { return true }`,
		"external":  `import "time"; type instant = time.Time; func f() instant { return instant{} }`,
		"pointer":   `type r struct{ p *int64 }; func f(r) bool { return true }`,
		"cycle":     `type a b; type b a; func f(a) bool { return true }`,
		"collision": `type r struct{ active, Active bool }; func f(r) bool { return true }`,
		"blank":     `type r struct{ _ bool }; func f() r { return r{} }`,
		"private":   `type r struct{ _id string }; func f(r) bool { return true }`,
		"shadowed":  `type int64 string; func f(int) bool { return true }`,
		"variadic":  `func f(...string) bool { return true }`,
		"generic":   `func f[T any](T) bool { return true }`,
		"results":   `func f() (x, y int64) { return }`,
		"void":      `func f() {}`,
	} {
		t.Run(name, func(t *testing.T) {
			out, err := gobridge.Source(map[string][]byte{"input.go": []byte("package p\n" + src)}, "f")
			if out != nil || !errors.Is(err, gobridge.ErrUnsupported) {
				t.Fatalf("wanted unsupported signature, got %s, %v", out, err)
			}
		})
	}
}

func TestInvalidTargetsDoNotFallBack(t *testing.T) {
	for name, src := range map[string]string{
		"method":    `type r bool; func (r) f() bool { return true }`,
		"collision": `var Go4tReference bool; func f() bool { return true }`,
		"syntax":    `func f(`,
	} {
		t.Run(name, func(t *testing.T) {
			out, err := gobridge.Source(map[string][]byte{"input.go": []byte("package p\n" + src)}, "f")
			if out != nil || err == nil || errors.Is(err, gobridge.ErrUnsupported) {
				t.Fatalf("wanted hard error, got %s, %v", out, err)
			}
		})
	}
}
