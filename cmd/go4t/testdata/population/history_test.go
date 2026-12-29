package population

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Checking a modified file on its own proves the statement in that file.
// Keep a consumer of the requested theorem outside the proof under test.
// This binds the conclusion for this fixed model, not arbitrary programs.
const historyConsumer = `package writers
law requested(shape List[Worker], todo List[Action]) {
  history(todo, idleList(shape), false) && holds(run(todo, idleList(shape), false))
} proof { rewrite populationSafety(shape, todo) { refl } }
`

func TestHistoryCertificate(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "go4t")
	if out, err := exec.Command("go", "build", "-o", tool, "../..").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	t.Run("writer", func(t *testing.T) { checkWriterHistory(t, tool) })
	t.Run("directed", func(t *testing.T) { checkDirectedHistory(t, tool) })
}

func checkDirectedHistory(t *testing.T, tool string) {
	for _, op := range []string{"check", "test"} {
		out, err := exec.Command(tool, op, "directed").CombinedOutput()
		if err != nil || op == "test" && !strings.Contains(string(out), "PASS testSinkFirst") {
			t.Fatalf("directed %s: %v %s", op, err, out)
		}
		t.Log(string(out))
	}
	dir := t.TempDir()
	for _, name := range []string{"history.gt", "preservation.gt"} {
		data, err := os.ReadFile(filepath.Join("directed", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	model, err := os.ReadFile("directed/model.gt")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ from, to, failed string }{
		{"Produce => activate(g)", "Produce => seal(g)", "actorLeft"},
		{"Consume => activate(g)", "Consume => seal(g)", "actorRight"},
		{"Seal => seal(g)", "Seal => Sealed", "thirdPartySeal"},
	} {
		bad := strings.Replace(string(model), tc.from, tc.to, 1)
		if err := os.WriteFile(filepath.Join(dir, "model.gt"), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(tool, "check", dir).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "law "+tc.failed+":") || !strings.Contains(string(out), "counterexample:") {
			t.Fatalf("expected %s to reject %s: %v %s", tc.failed, tc.to, err, out)
		}
		t.Logf("rejected %s via %s", tc.to, tc.failed)
	}
}

func checkWriterHistory(t *testing.T, tool string) {
	dir := t.TempDir()
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("writer", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(failure string) {
		t.Helper()
		out, err := exec.Command(tool, "check", dir).CombinedOutput()
		if (err == nil) != (failure == "") || !strings.Contains(string(out), failure) {
			t.Fatalf("expected diagnostic %q, got %v: %s", failure, err, out)
		}
		if failure != "" {
			for _, line := range strings.Split(string(out), "\n") {
				if strings.Contains(line, failure) {
					t.Logf("rejected: %s", line)
					break
				}
			}
		}
	}
	model, proof := read("model.gt"), read("history.gt")
	write("model.gt", model)
	write("history.gt", proof)
	bridge := read("preservation.gt")
	write("preservation.gt", bridge)
	write("request.gt", historyConsumer)
	write("examples.gt", read("examples.gt"))
	check("")
	if out, err := exec.Command(tool, "test", dir).CombinedOutput(); err != nil || !strings.Contains(string(out), "PASS testActorChanges") {
		t.Fatalf("actor changes: %v %s", err, out)
	} else {
		t.Log(string(out))
	}

	// With a writer in the suffix a release really can clear the busy bit.
	write("preservation.gt", strings.Replace(bridge, "requires free(xs)", "", 1))
	check("busyStutter")
	write("preservation.gt", bridge)
	write("model.gt", strings.Replace(model, "RetryRelease => g", "RetryRelease => match a { Retired => false; _ => g }", 1))
	check("busyStutter")
	write("model.gt", model)

	// The characterization must reject a definition checking adjacent
	// positions only, even if repeated worker values are separated by an Idle.
	write("model.gt", strings.Replace(model, "!writing(a) || free(tail)", "!writing(a) || (match tail { Nil => true; Cons(b, _) => !writing(b) })", 1))
	check("excludeTwo")
	write("model.gt", model)

	// Dropping the preservation rewrite must not silently become induction.
	write("history.gt", strings.Replace(proof, "rewrite preserve(xs, g, q.at, q.event) { refl }", "refl", 1))
	check("historySafety")
	write("history.gt", proof)
	// A scheduler that silently selects the first slot still preserves
	// exclusivity, but must fail the independent arbitrary-position theorem.
	write("model.gt", strings.Replace(model, "Next(q) => prepend(a, advance(tail, g, q, e))", "Next(q) => World(busyAfter(g, a, e), Cons(workerAfter(g, a, e), tail))", 1))
	check("focus")
	write("model.gt", model)

	prefix, _, found := strings.Cut(proof, "law populationSafety(")
	if !found {
		t.Fatal("missing final theorem")
	}
	write("history.gt", prefix+`law populationSafety(shape List[Worker], todo List[Action]) { free(idleList(shape)) } proof { rewrite idleFree(shape) { refl } }`)
	write("request.gt", "package writers\n")
	check("") // Valid theorem about initialization, not safety after arbitrary events.
	write("request.gt", historyConsumer)
	check("requested")
	write("history.gt", prefix+`law populationSafety(shape List[Worker], todo List[Action]) {
  history(todo, idleList(shape), false) && holds(run(todo, idleList(shape), false))
} proof { sample(2) }`)
	check("cannot rewrite sampled law")
}
