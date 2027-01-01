package lsp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/reoring/go4t/modules"
)

func diagnosticsFor(t *testing.T, uri string, data json.RawMessage) []Diagnostic {
	t.Helper()
	var msg struct{ Params struct{ URI string } }
	if err := json.Unmarshal(data, &msg); err != nil || msg.Params.URI != uri {
		t.Fatalf("want diagnostics for %s, got %s (%v)", uri, data, err)
	}
	return diagnostics(t, data)
}

func TestSpecNavigationAndEdits(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "neighbor.gt"), []byte("package lib\nimport \"go:fmt\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := client(t, Options{GoBinder: func(dir string) modules.GoBinder {
		t.Errorf("opening a request initialized a Go binder for %s", dir)
		return nil
	}})
	uri := fileURI(filepath.Join(dir, "pick.gt"))
	// U+10428 takes two UTF-16 code units. A binder resembling a lowered
	// clause name must still resolve locally, not appear as an extra law.
	src := "spec pick(_specClause1 Int, n\U00010428 Int) Int {\r\n  n\U00010428 > 0 => result == _specClause1\r\n}\r\n"
	if ds := diagnosticsFor(t, uri, c.notify("textDocument/didOpen", openParams(uri, src))); len(ds) != 0 {
		t.Fatal(ds)
	}
	doc := map[string]string{"uri": uri}
	symbols := map[string]any{"textDocument": doc}
	data := c.request("textDocument/documentSymbol", symbols)
	var outline struct{ Result []DocumentSymbol }
	if err := json.Unmarshal(data, &outline); err != nil {
		t.Fatal(err)
	}
	if len(outline.Result) != 1 || outline.Result[0].Name != "pick" || outline.Result[0].Detail != "func(Int, Int) Int" || outline.Result[0].SelectionRange != (Range{Position{0, 5}, Position{0, 9}}) {
		t.Fatalf("spec outline: %s", data)
	}
	use := map[string]any{"textDocument": doc, "position": Position{1, 23}}
	data = c.request("textDocument/hover", use)
	var hover struct {
		Result struct {
			Contents struct{ Value string }
			Range    Range
		}
	}
	if err := json.Unmarshal(data, &hover); err != nil || hover.Result.Contents.Value != "_specClause1 : Int" || hover.Result.Range != (Range{Position{1, 23}, Position{1, 35}}) {
		t.Fatalf("spec hover: %s", data)
	}
	data = c.request("textDocument/definition", use)
	var def struct{ Result Location }
	if err := json.Unmarshal(data, &def); err != nil || def.Result != (Location{uri, Range{Position{0, 10}, Position{0, 22}}}) {
		t.Fatalf("spec binder: %s", data)
	}
	bad := strings.Replace(src, "== _specClause1", "== true", 1)
	ds := diagnosticsFor(t, uri, c.notify("textDocument/didChange", changeParams(uri, bad, 2)))
	if len(ds) != 1 || ds[0].Message != "type mismatch: expected Int, got Bool" || ds[0].Range != (Range{Position{1, 23}, Position{1, 27}}) {
		t.Fatalf("spec diagnostic: %+v", ds)
	}
	for _, method := range []string{"hover", "definition"} {
		if got := c.request("textDocument/"+method, use); !strings.Contains(string(got), `"result":null`) {
			t.Fatalf("stale %s: %s", method, got)
		}
	}
	if got := c.request("textDocument/documentSymbol", symbols); !strings.Contains(string(got), `"result":[]`) {
		t.Fatalf("stale symbols: %s", got)
	}
	withImport := "package request\nimport \"go:fmt\"\n" + src
	ds = diagnosticsFor(t, uri, c.notify("textDocument/didChange", changeParams(uri, withImport, 3)))
	if len(ds) != 1 || ds[0].Range.Start != (Position{1, 0}) || !strings.Contains(ds[0].Message, "cannot import") {
		t.Fatalf("request import: %+v", ds)
	}
}

func TestSynthesisDocumentsAreIndependent(t *testing.T) {
	dir := t.TempDir()
	finite := "package request\nsynth func pick(x Bool) Bool\nlaw same(x Bool) { pick(x) == x } proof { refl }\n"
	broken := "spec pick(x Int) Int { # }\n"
	for name, src := range map[string]string{"finite.gt": finite, "spec.gt": broken} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var binders atomic.Int32
	c := client(t, Options{GoBinder: func(string) modules.GoBinder {
		binders.Add(1)
		return nil
	}})
	libURI := fileURI(filepath.Join(dir, "lib.gt"))
	finiteURI := fileURI(filepath.Join(dir, "finite.gt"))
	specURI := fileURI(filepath.Join(dir, "spec.gt"))
	lib := "package lib\nfunc pick(x Int) Int { x }\nfunc spec() Int { pick(1) }\n"
	if ds := diagnosticsFor(t, libURI, c.notify("textDocument/didOpen", openParams(libURI, lib))); len(ds) != 0 {
		t.Fatal(ds)
	}
	before := binders.Load()
	if ds := diagnosticsFor(t, finiteURI, c.notify("textDocument/didOpen", openParams(finiteURI, finite))); len(ds) != 0 {
		t.Fatal(ds)
	}
	ds := diagnosticsFor(t, specURI, c.notify("textDocument/didOpen", openParams(specURI, broken)))
	if len(ds) != 1 || ds[0].Message != "unexpected character '#'" {
		t.Fatalf("lexer: %+v", ds)
	}
	// Even an edit invalid before its first marker must not join the package.
	if ds := diagnosticsFor(t, specURI, c.notify("textDocument/didChange", changeParams(specURI, "#", 2))); len(ds) != 1 {
		t.Fatal(ds)
	}
	data := c.request("textDocument/definition", positionParams(finiteURI, finite, "pick(x)", 0))
	var def struct{ Result Location }
	if err := json.Unmarshal(data, &def); err != nil || def.Result != (Location{finiteURI, Range{Position{1, 11}, Position{1, 15}}}) {
		t.Fatalf("finite law call: %s", data)
	}
	if got := c.request("textDocument/hover", positionParams(libURI, lib, "pick(1)", 0)); !strings.Contains(string(got), "pick : func(Int) Int") {
		t.Fatalf("ordinary neighbor: %s", got)
	}
	fixed := "spec pick(x Int) Bool { result == (x > 0) }\n"
	if ds := diagnosticsFor(t, specURI, c.notify("textDocument/didChange", changeParams(specURI, fixed, 3))); len(ds) != 0 {
		t.Fatal(ds)
	}
	params := map[string]any{"textDocument": map[string]string{"uri": specURI}}
	if ds := diagnosticsFor(t, specURI, c.notify("textDocument/didClose", params)); len(ds) != 0 {
		t.Fatal(ds)
	}
	if got := c.request("textDocument/documentSymbol", params); !strings.Contains(string(got), `"result":[]`) {
		t.Fatalf("closed request: %s", got)
	}
	if ds := diagnosticsFor(t, specURI, c.notify("textDocument/didOpen", openParams(specURI, fixed))); len(ds) != 0 {
		t.Fatal(ds)
	}
	if got := c.request("textDocument/hover", positionParams(specURI, fixed, "pick(", 0)); !strings.Contains(string(got), "pick : func(Int) Bool") {
		t.Fatalf("reopened request: %s", got)
	}
	if binders.Load() != before {
		t.Fatal("request changes rechecked the neighboring package")
	}
}

func TestSynthesisOverlayReplacesOrdinaryDefinition(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.gt")
	if err := os.WriteFile(path, []byte("package lib\nfunc value() Int { 1 }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	uri, userURI := fileURI(path), fileURI(filepath.Join(dir, "b.gt"))
	user := "package lib\nfunc use() Int { value() }\n"
	c := client(t)
	if ds := diagnosticsFor(t, userURI, c.notify("textDocument/didOpen", openParams(userURI, user))); len(ds) != 0 {
		t.Fatal(ds)
	}
	request := "spec value(x Int) Int { result == x }\n"
	for _, step := range []struct {
		method  string
		params  any
		missing bool
	}{
		{"didOpen", openParams(uri, request), true},
		{"didChange", changeParams(uri, "package lib\nfunc value() Int { 2 }\n", 2), false},
		{"didChange", changeParams(uri, request, 3), true},
		{"didClose", map[string]any{"textDocument": map[string]string{"uri": uri}}, false},
	} {
		if ds := diagnosticsFor(t, uri, c.notify("textDocument/"+step.method, step.params)); len(ds) != 0 {
			t.Fatal(ds)
		}
		ds := diagnosticsFor(t, userURI, c.receive())
		if step.missing {
			if len(ds) != 1 || ds[0].Message != "unknown identifier value" {
				t.Fatalf("stale package definition after %s: %+v", step.method, ds)
			}
		} else if len(ds) != 0 {
			t.Fatalf("ordinary definition not restored after %s: %+v", step.method, ds)
		}
	}
}
