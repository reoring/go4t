package driver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/reoring/go4t/verify"
)

func TestCompiledReports(t *testing.T) {
	// A surrounding workspace must not affect the private module's build.
	t.Setenv("GOWORK", filepath.Join(t.TempDir(), "missing.work"))
	m, err := New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		m.Close()
		if _, err := os.Stat(m.Dir); !os.IsNotExist(err) {
			t.Errorf("private module left behind: %v", err)
		}
	})
	if err := m.WritePackage("original", map[string][]byte{
		"go4t_reference.go": []byte("package original\nfunc Decide(x int64) int64 { return x }\n"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := WriteNew(filepath.Join(m.Dir, "original", "go4t_reference.go"), nil); !errors.Is(err, os.ErrExist) {
		t.Fatalf("bridge collision: %v", err)
	}
	if err := m.WritePackage("candidate", map[string][]byte{
		"decision.go": []byte("package candidate\nfunc Decide(x int64) int64 { return x + 1 }\n"),
	}); err != nil {
		t.Fatal(err)
	}
	const source = Head + `import (
 "time"
 "go4trun/original"
 "github.com/reoring/go4t/verify/finite"
)
func main() {
 var domain verify.Domain
 if err := json.NewDecoder(os.Stdin).Decode(&domain); err != nil { panic(err) }
 result := finite.Compare(original.Decide, candidate.Decide, domain)
 if err := finite.Encode(json.NewEncoder(os.Stdout), result); err != nil { panic(err) }
 if len(os.Args) > 1 {
  switch os.Args[1] {
  case "extra": os.Stdout.WriteString("{}\n")
  case "slow": time.Sleep(time.Second)
  }
 }
}
`
	ctx := context.Background()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := m.Build(canceled, source); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled build: %v", err)
	}
	if err := m.Build(ctx, source); err != nil {
		t.Fatal(err)
	}
	input := []byte(`{"Ints":[9223372036854775807]}`)
	if _, err := m.Run(canceled, time.Second, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled run: %v", err)
	}
	if r, err := m.Run(ctx, time.Millisecond, input, "slow"); err != nil || r.Verdict != verify.Bounded || r.Reason != "execution timeout" {
		t.Fatalf("timeout: %+v, %v", r, err)
	}
	if _, err := m.Run(ctx, 5*time.Second, input, "extra"); err == nil || err.Error() != "expected a single verification report; check that the package does not write to stdout" {
		t.Fatalf("second report: %v", err)
	}
	r, err := m.Run(ctx, 5*time.Second, input)
	const max = json.Number("9223372036854775807")
	if err != nil || r.Verdict != verify.Counterexample || len(r.Inputs) != 1 || r.Inputs[0] != max || r.Want != max || r.Got != json.Number("-9223372036854775808") {
		t.Fatalf("overflow witness: %+v, %v", r, err)
	}
}
