package contract

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const observationSpec = `{
  "version":1,"target":"safe",
  "assumptions":[{"id":"fence","statement":"Reject older writes.","event":"Arrive",
    "evidence":{"test":"TestFence","build":"receiver-2","scope":"isolated"}}]
}
`

const projectionSpec = `{"version":1,"target":"decide","projection":[
  {"id":"flag","stage":"first","preserve":"x.full"},
  {"id":"same","stage":"decide","fact":"sameHead","expect":"x.a == x.b"}]}`

func writeGateFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeObservation(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	writeGateFile(t, path, string(data))
}

func observationFixture(t *testing.T) (string, string, Receipt) {
	t.Helper()
	dir := t.TempDir()
	spec := filepath.Join(dir, "contract.json")
	file := filepath.Join(dir, "receipt.json")
	const data = "rejected\n"
	r := Receipt{
		Version: Version, Pins: Pins{Test: "TestFence", Build: "receiver-2", Scope: "isolated"},
		Assumption: "fence", Outcome: "SUPPORTED", Artifact: "observation",
		SubjectSHA256:  Fingerprint("model"),
		ContractSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(observationSpec))),
		ArtifactSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(data))),
	}
	writeGateFile(t, spec, observationSpec)
	writeGateFile(t, filepath.Join(dir, r.Artifact), data)
	writeObservation(t, file, r)
	return spec, file, r
}

func TestLoadContractSelectorsAndDigest(t *testing.T) {
	spec, file, r := observationFixture(t)
	in, err := Load(spec, []string{file}, "safe", "explore")
	if err != nil {
		t.Fatal(err)
	}
	if in.Digest != r.ContractSHA256 || len(in.Receipts) != 1 || in.Receipts[0] != r {
		t.Fatalf("wrong digest or receipt: %+v", in)
	}
	if in.ValidateSelectors([]string{"Arrive"}) != nil || in.ValidateSelectors([]string{"arrive"}) == nil {
		t.Fatal("expected exact event names")
	}
	for _, args := range [][2]string{{"", "explore"}, {"Safe", "explore"}, {"safe", "native"}, {"safe", "other"}} {
		if _, err := Load(spec, nil, args[0], args[1]); err == nil {
			t.Errorf("accepted target/scope %v", args)
		}
	}
	writeGateFile(t, spec, projectionSpec)
	if _, err := Load(spec, nil, "decide", "explore"); err == nil {
		t.Error("accepted projection on explore")
	}
	writeGateFile(t, spec, strings.TrimSuffix(projectionSpec, "}")+`,"assumptions":[{"id":"a","stage":"other","statement":"External."}]}`)
	in, err = Load(spec, nil, "decide", "native")
	if err != nil {
		t.Fatal(err)
	}
	if in.ValidateSelectors([]string{"first", "decide", "other"}) != nil ||
		in.ValidateSelectors([]string{"first", "decide"}) == nil || in.ValidateSelectors([]string{"other", "decide"}) == nil {
		t.Fatal("expected exact projection and assumption stages")
	}
}

func TestRejectContractDeclarations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.json")
	for _, doc := range []string{
		`{}`, `{"version":1,"target":"safe","assumptions":[],"projection":[]}`,
		`{"version":1,"assumptions":[{"id":"a","statement":"x"}]}`,
		`{"version":2,"target":"safe","assumptions":[{"id":"a","statement":"x"}]}`,
		`{"target":"safe","assumptions":[{"id":"a","statement":"x"}]}`,
		`{"version":1,"target":"safe","target":"safe","assumptions":[{"id":"a","statement":"x"}]}`,
		`{"version":1,"Target":"safe","assumptions":[{"id":"a","statement":"x"}]}`,
	} {
		writeGateFile(t, path, doc)
		if _, err := Load(path, nil, "safe", "native"); err == nil {
			t.Errorf("accepted %s", doc)
		}
	}
	for _, fields := range []string{
		`"assumptions":[{"statement":"x"}]`, `"assumptions":[{"id":"a"}]`,
		`"assumptions":[{"id":"a","statement":" \t"}]`, `"assumptions":[{"id":"","statement":"x"}]`,
		`"assumptions":[{"id":"a","statement":"x","status":"SUPPORTED"}]`,
		`"assumptions":[{"id":"a","statement":"x","stage":""}]`,
		`"assumptions":[{"id":"a","statement":"x","event":"Arrive","stage":"s"}]`,
		`"assumptions":[{"id":"a","statement":"x","evidence":null}]`,
		`"assumptions":[{"id":"a","statement":"x","evidence":{"test":"t","scope":"s"}}]`,
		`"assumptions":[{"id":"a","statement":"x","evidence":{"test":"t","build":"main","scope":"s"}}]`,
		`"assumptions":[{"id":"a","statement":"x","evidence":{"Test":"t","build":"b1","scope":"s"}}]`,
		`"assumptions":[{"id":"a","statement":"x"},{"id":"a","statement":"y"}]`,
		`"assumptions":[{"id":"a","statement":"x"}],"projection":[{"id":"a","stage":"s","preserve":"true"}]`,
		`"projection":[{"id":"a","stage":"s","preserve":"true"},{"id":"a","stage":"t","preserve":"false"}]`,
		`"projection":[{"id":"a","preserve":"true"}]`, `"projection":[{"stage":"s","preserve":"true"}]`,
		`"projection":[{"id":"a","stage":"s"}]`, `"projection":[{"id":"a","stage":"s","expect":"true"}]`,
		`"projection":[{"id":"a","stage":"s","fact":"f"}]`,
		`"projection":[{"id":"a","stage":"s","preserve":"true","fact":"f","expect":"true"}]`,
		`"projection":[{"id":"a","stage":"s","preserve":"true","expect":""}]`,
	} {
		writeGateFile(t, path, `{"version":1,"target":"safe",`+fields+`}`)
		if _, err := Load(path, nil, "safe", "native"); err == nil {
			t.Errorf("accepted %s", fields)
		}
	}
}

func TestRejectInvalidReceipts(t *testing.T) {
	spec, file, original := observationFixture(t)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"version", "test", "build", "scope", "assumption", "outcome", "artifact", "artifact_sha256", "subject_sha256", "contract_sha256"} {
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		delete(doc, field)
		writeObservation(t, file, doc)
		if _, err := Load(spec, []string{file}, "safe", "explore"); err == nil {
			t.Errorf("accepted missing %s", field)
		}
	}
	for _, doc := range []string{
		strings.Replace(string(data), `"test":`, `"Test":`, 1),
		strings.Replace(string(data), `"test":`, `"test":"other","test":`, 1),
		strings.Replace(string(data), `"test":`, `"pins":{},"test":`, 1),
	} {
		writeGateFile(t, file, doc)
		if _, err := Load(spec, []string{file}, "safe", "explore"); err == nil {
			t.Errorf("accepted malformed receipt %s", doc)
		}
	}
	for _, change := range []func(*Receipt){
		func(r *Receipt) { r.Version++ }, func(r *Receipt) { r.Assumption = "other" },
		func(r *Receipt) { r.Outcome = "OPEN" }, func(r *Receipt) { r.Pins = Pins{} },
		func(r *Receipt) { r.Test = " " }, func(r *Receipt) { r.Build = "refs/heads/feature" },
		func(r *Receipt) { r.Scope = "" }, func(r *Receipt) { r.SubjectSHA256 = strings.Repeat("A", 64) },
		func(r *Receipt) { r.ContractSHA256 = "123" }, func(r *Receipt) { r.ArtifactSHA256 = Fingerprint("other") },
	} {
		r := original
		change(&r)
		writeObservation(t, file, r)
		if _, err := Load(spec, []string{file}, "safe", "explore"); err == nil {
			t.Errorf("accepted invalid receipt %+v", r)
		}
	}
}

func TestRejectArtifactEscapes(t *testing.T) {
	spec, file, r := observationFixture(t)
	dir := filepath.Dir(file)
	for _, name := range []string{".", "..", "../observation", "sub/observation", `sub\observation`,
		filepath.Join(dir, r.Artifact), "file:observation", "https://example.invalid/observation"} {
		r.Artifact = name
		writeObservation(t, file, r)
		if _, err := Load(spec, []string{file}, "safe", "explore"); err == nil || !strings.Contains(err.Error(), "sibling") {
			t.Errorf("artifact %q: %v", name, err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("observation", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"folder", "link", "missing"} {
		r.Artifact = name
		writeObservation(t, file, r)
		if _, err := Load(spec, []string{file}, "safe", "explore"); err == nil {
			t.Errorf("accepted artifact %q", name)
		}
	}
}
