package symbolic

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/driver"
)

// This model's only equality guard is in safe, not in the step function.
// Refute direct induction on a safe but unreachable state. It is not a
// counterexample from initial(), unlike the lost-cancellation mutation.
func TestReservation(t *testing.T) {
	const model = "reservation/model.gt"
	original := source(t, model)
	const advance = "Advance => s{current: s.current + 1, pending: false}"
	if strings.Count(original, advance) != 1 {
		t.Fatal("missing cancellation site")
	}
	mutant := strings.Replace(original, advance, "Advance => s{current: s.current + 1}", 1)
	direct := `
law safetyAlone(s State, e Event) requires safe(s) {
  safe(step(s, e))
} proof {
  match s.sent {
    true => refl
    false => match e {
      Issue | Advance | Revoke => refl
      Deliver => match s.pending && !s.revoked
    }
  }
}
`
	out, status := checkGT(t, original+direct)
	if status != 1 || !strings.Contains(out, "law safetyAlone: stuck normal forms differ") {
		t.Fatalf("expected failed safety induction: %s", out)
	}
	eq := reservationPredicate(t)
	proof := extractReservation(t, eq)
	if out, status = checkGT(t, mutant+"\n"+proof); status != 1 || !strings.Contains(out, "law preservation: stuck normal forms differ") {
		t.Fatalf("cancellation mutation did not fail preservation: %s", out)
	}
	proof = "package reservation\n\n" + strings.TrimLeft(proof, "\n")
	// Publish only the actual two checker inputs, never a search snapshot or
	// an interpreted substitute. The experiment runner can archive the bytes.
	dir := t.TempDir()
	for name, text := range map[string]string{"model.gt": original, "reservation.proof.gt": proof} {
		if err := driver.WriteNew(filepath.Join(dir, name), []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(cli, "check", dir)
	cmd.Env = append(os.Environ(), "PATH="+t.TempDir())
	if b, err := cmd.CombinedOutput(); err != nil || len(b) != 0 {
		t.Fatalf("recheck standalone package: %v\n%s", err, b)
	}
	mod, err := driver.PrepareBuildModule("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mod.Close)
	bad := filepath.Join(t.TempDir(), "mutant.gt")
	if err := driver.WriteNew(bad, []byte(mutant)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ pkg, path string }{{"healthy", dir}, {"mutant", bad}} {
		if b, err := exec.Command(cli, "build", "--emit-go", filepath.Join(mod.Dir, tc.pkg), "--package", tc.pkg, tc.path).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", tc.pkg, err, b)
		}
	}
	ctx := context.Background()
	if err := mod.Build(ctx, reservationReplay); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Trace  [4][2]int64
		Checks int
	}
	if err := mod.RunJSON(ctx, 5*time.Second, nil, &got); err != nil {
		t.Fatal(err)
	}
	if got.Trace != [4][2]int64{{0, 0}, {0, 1}, {1, 1}, {2, 1}} || got.Checks != 6 {
		t.Fatalf("unexpected replay: %+v", got)
	}
	t.Logf("derived %s; safety alone not inductive; base, preservation, consequence checked with empty PATH; Issue,Advance,Deliver confirmed only on mutant: %v; %d compiled controls", eq, got.Trace, got.Checks)
	t.Logf("reservation.proof.gt base64=%s", base64.StdEncoding.EncodeToString([]byte(proof)))
}

const reservationReplay = `package main
import (
 "os"
 "encoding/json"
 "math"
 a "go4trun/healthy"
 b "go4trun/mutant"
)
func main() {
 var report struct{Trace [4][2]int64; Checks int}
 check:=func(ok bool){if !ok{panic("reservation replay failed")};report.Checks++}
 x:=a.State{Current:10,Request:99,Pending:true}
 check(a.Safe(x) && !a.Safe(a.Step(x,a.EventDeliver)) && !a.Discovered(x))
 y:=a.Step(a.Initial(),a.EventIssue)
 check(a.Step(y,a.EventDeliver).Sent && a.Safe(a.Step(y,a.EventDeliver)))
 check(!a.Step(a.Step(y,a.EventRevoke),a.EventDeliver).Sent)
 z:=a.Step(a.Step(y,a.EventAdvance),a.EventDeliver)
 check(a.Safe(z) && !z.Sent)
 high:=a.Step(a.State{Current:math.MaxInt64},a.EventIssue)
 wrap:=a.Step(high,a.EventDeliver)
 check(a.Discovered(high) && wrap.Sent && wrap.Current==math.MinInt64 && a.Safe(wrap))
 bad:=b.Initial()
 report.Trace[0]=[2]int64{bad.Current,bad.Request}
 for i,e:=range []b.Event{b.EventIssue,b.EventAdvance,b.EventDeliver} {
  if !b.Safe(bad){panic("earlier violation")}
  bad=b.Step(bad,e)
  report.Trace[i+1]=[2]int64{bad.Current,bad.Request}
 }
 check(!b.Safe(bad) && bad.Sent)
 if err:=json.NewEncoder(os.Stdout).Encode(report);err!=nil{panic(err)}
}`
