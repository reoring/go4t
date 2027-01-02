package history_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// All five packages are generated before the consumer builds. Only the
// requirements and wire binding vary. Use -artifacts to keep the experiment.
func TestReleaseApproval(t *testing.T) {
	dir := t.ArtifactDir()
	policies, cli, run := newConsumer(t, dir)
	t.Setenv("GO4T_TEST_CLI", cli)
	for src, dst := range map[string]string{
		"testdata/release": ".", filepath.Join(policies, "release"): "release",
		filepath.Join(policies, "publication"):        "original",
		filepath.Join(policies, "publication-revoke"): "revocable",
		filepath.Join(policies, "publication-open"):   "open",
	} {
		if err := os.CopyFS(filepath.Join(dir, dst), os.DirFS(src)); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for name, answer := range map[string]string{"keep": "Live", "change": "Waiting"} {
		run(dir, cli, "synth", "open/requirements.gt", "--interactive", "--answer", "Live,Revoke="+answer, "-o", name)
	}
	inputs := []string{"original", "revocable", "open", "keep", "change", "release"}
	args := []string{"synth", "--incremental", "--json", "-o", "final"}
	for _, input := range inputs {
		args = append(args, input+"/requirements.gt")
	}
	out := run(dir, cli, args...)
	if err := os.WriteFile(filepath.Join(dir, "revisions.jsonl"), out, 0600); err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(out), []byte{'\n'})
	if len(lines) != len(inputs) {
		t.Fatalf("expected one response per input: %s", out)
	}
	for i, input := range inputs {
		var r struct {
			Outcome  string
			Search   struct{ Tables, Solutions int }
			Question struct{ State, Event string }
			Reuse    struct{ Rechecked, Reused int }
		}
		if err := json.Unmarshal(lines[i], &r); err != nil {
			t.Fatal(err)
		}
		if input == "open" {
			if r.Outcome != "UNDERSPECIFIED" || r.Search.Solutions != 3 || r.Question.State != "Live" || r.Question.Event != "Revoke" {
				t.Fatalf("wrong question: %s", lines[i])
			}
			continue
		}
		if r.Outcome != "SYNTHESIZED" || r.Search.Solutions != 1 {
			t.Fatalf("no unique release: %s", lines[i])
		}
		if (input == "keep" || input == "change") && (r.Reuse.Rechecked != 0 || r.Reuse.Reused != 19683) {
			t.Fatalf("rechecked an answer: %s", lines[i])
		}
		version := map[string]string{"original": "v1", "revocable": "v2", "keep": "v3", "change": "v4", "release": "v5"}[input]
		binding := "release/v2.json"
		switch version {
		case "v1":
			binding = "release/v1.json"
		case "v5":
			binding = "release/binding.json"
		}
		source := input + "/requirements.gt"
		run(dir, cli, "controller", source, "--machine-binding", binding, "-o", version)
		run(dir, cli, "check", version+"/source")
		var report struct {
			Search       struct{ Tables, Solutions int }
			Artifacts    map[string]string `json:"artifacts_sha256"`
			Requirements string            `json:"requirements_sha256"`
		}
		if err := json.Unmarshal(read(version+"/report.json"), &report); err != nil {
			t.Fatal(err)
		}
		if report.Search != r.Search || report.Requirements != fmt.Sprintf("%x", sha256.Sum256(read(source))) || len(report.Artifacts) == 0 || !bytes.Equal(read(binding), read(version+"/binding.json")) {
			t.Fatalf("%s input or search mismatch", version)
		}
		for file, want := range report.Artifacts {
			if fmt.Sprintf("%x", sha256.Sum256(read(version+"/"+file))) != want {
				t.Fatalf("%s/%s digest mismatch", version, file)
			}
		}
	}
	for _, pair := range [][2]string{{"v2", "v3"}, {"keep", "v3"}, {"change", "v4"}, {"final", "v5"}} {
		if !bytes.Equal(read(pair[0]+"/machine.ir.json"), read(pair[1]+"/machine.ir.json")) {
			t.Fatalf("different machines: %v", pair)
		}
	}
	if !bytes.Equal(read("v3/crd.yaml"), read("v4/crd.yaml")) {
		t.Fatal("breaking control must have identical schema")
	}
	// Link the verified v5 source once. Candidate replay calls the exported
	// parameterized transition; the CLI oracle compiles each fixed contract.
	if err := os.CopyFS(filepath.Join(dir, "system/core"), os.DirFS(filepath.Join(dir, "v5/source"))); err != nil {
		t.Fatal(err)
	}
	run(dir, cli, "build", "--emit-go", "model", "--package", "model", "system")
	run(dir, "go", "test", "-count=1", "-v", "-timeout=110s", ".")
}
