package lab

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

const measureChild = "GO4T_ABSTRACTION_MEASURE_CHILD"

type measurePlan struct {
	Profile  Profile
	Quotient bool
	Queries  int // zero: certificate only, followed by a separate diagnostic
}

type measureReading struct {
	Name  string
	Value int64
}

type measureSample struct {
	Readings []measureReading
	Verdicts string
}

// Read this executable's high-water mark, not the parent's or a Go heap
// snapshot. The normal path ends before any diagnostic pair allocation.
func (r *measureSample) peak(t *testing.T, name string) {
	if runtime.GOOS != "linux" {
		return
	}
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := strings.Cut(string(data), "VmHWM:")
	var kib int64
	if _, err := fmt.Sscanf(tail, "%d kB", &kib); !ok || err != nil {
		t.Fatalf("cannot read VmHWM: %v", err)
	}
	r.Readings = append(r.Readings, measureReading{name + "_KiB", kib})
}

func measurePipeline(t *testing.T, plan measurePlan) measureSample {
	r := measureSample{Readings: make([]measureReading, 0, 10)}
	start := time.Now()
	last := start
	lap := func(name string) {
		now := time.Now()
		r.Readings = append(r.Readings, measureReading{name, now.Sub(last).Nanoseconds()})
		last = now
	}
	s, _ := finalizer(plan.Profile)
	lap("discovery")
	g := s.Graph()
	lap("materialization")
	var class []int
	if plan.Quotient {
		p := refine(g)
		class = p.Class
		lap("refine")
		tests := basis(p.Q)
		lap("basis")
		if err := checkExact(s, p); err != nil {
			t.Fatal(err)
		}
		lap("checkExact")
		if err := checkBasis(p.Q, tests); err != nil {
			t.Fatal(err)
		}
		lap("checkBasis")
		g = p.Q
	}
	r.Readings = append(r.Readings, measureReading{"setup", last.Sub(start).Nanoseconds()})
	if plan.Queries == 0 {
		r.peak(t, "certificate_peak")
		last = time.Now()
		if err := checkPairs(g); err != nil {
			t.Fatal(err)
		}
		lap("checkPairs")
		r.peak(t, "certificate_plus_checkPairs_peak")
		return r
	}

	model := temporalSource(g)
	type failure struct {
		vector  temporalVector
		witness *temporal.Witness
	}
	failures := make([]failure, 0, plan.Queries)
	var outcomes strings.Builder
	for code := range plan.Queries {
		v := temporalVector{1, 2, 1, 1}
		if plan.Queries != 1 {
			n := code
			for i := range v {
				v[i], n = n%3, n/3
			}
		}
		result := temporalSearch(t, model, v.options())
		if result.Transitions != uint64(model.States*len(model.Events)) {
			t.Fatalf("fairness %v: incomplete edge coverage %+v", v, result)
		}
		if result.Verdict == verify.Exhaustive {
			outcomes.WriteByte('E')
		} else {
			outcomes.WriteByte('C') // temporalSearch requires a counterexample with a witness
			failures = append(failures, failure{v, result.Witness})
		}
	}
	lap("search")
	r.Verdicts = outcomes.String()
	r.Readings = append(r.Readings, measureReading{"total", last.Sub(start).Nanoseconds()})
	r.peak(t, "pipeline_peak")
	if len(failures) > 0 {
		// A graph witness is not an emitted-model witness. Charge both
		// pipelines for fresh replay, and the quotient for lifting as well.
		confirm := time.Now()
		for _, x := range failures {
			opts := x.vector.options()
			if plan.Quotient {
				temporalReplay(t, s, class, opts, x.witness)
			} else {
				opts.Replay = &x.witness.Lasso
				if got := temporal.Check(temporalModel(s), opts); got.Verdict != verify.Counterexample {
					t.Fatalf("concrete replay %v: %+v", x.vector, got)
				}
			}
		}
		d := time.Since(confirm)
		r.Readings = append(r.Readings, measureReading{"confirmation", d.Nanoseconds()}, measureReading{"confirmed_total", (last.Sub(start) + d).Nanoseconds()})
		r.peak(t, "confirmed_peak")
	}
	return r
}

// Only this test runs in a child. It never launches another process.
func TestMeasureChild(t *testing.T) {
	payload := os.Getenv(measureChild)
	if payload == "" {
		return
	}
	var plan measurePlan
	if err := json.Unmarshal([]byte(payload), &plan); err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(measurePipeline(t, plan)); err != nil {
		t.Fatal(err)
	}
}

func measureOnce(t *testing.T, plan measurePlan) measureSample {
	if runtime.GOOS != "linux" {
		return measurePipeline(t, plan)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestMeasureChild$")
	cmd.Env = append(os.Environ(), measureChild+"="+string(payload))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("measurement %+v: %v\n%s", plan, err, out)
	}
	var r measureSample
	// The test driver prints PASS after the single JSON record.
	if err := json.NewDecoder(bytes.NewReader(out)).Decode(&r); err != nil {
		t.Fatalf("measurement %+v: %v\n%s", plan, err, out)
	}
	return r
}

func measureSeries(t *testing.T, name string, plan measurePlan) (string, time.Duration) {
	var runs [3]measureSample
	for i := range runs {
		runs[i] = measureOnce(t, plan)
		if runs[i].Verdicts != runs[0].Verdicts {
			t.Fatalf("%s changed verdicts: %s vs %s", name, runs[0].Verdicts, runs[i].Verdicts)
		}
	}
	var total time.Duration
	for i, reading := range runs[0].Readings {
		var samples [len(runs)]int64
		for j, run := range runs {
			samples[j] = run.Readings[i].Value
		}
		ordered := samples
		slices.Sort(ordered[:])
		median := ordered[len(ordered)/2]
		t.Logf("J %s %s samples=%v median=%d", name, reading.Name, samples, median)
		if reading.Name == "total" {
			total = time.Duration(median)
		}
	}
	return runs[0].Verdicts, total
}

func TestMeasureFinalizer(t *testing.T) {
	t.Log("J: 3 fresh setups per case; wall ns excluding process/compiler startup and encoding. Direct: discovery+materialization; quotient adds refine+basis+checkExact+checkBasis. checkPairs diagnostic only.")
	if runtime.GOOS == "linux" {
		t.Log("J: isolated process peak RSS KiB (VmHWM), including Go runtime and setup. Certificate peaks before/after diagnostic are cumulative, not allocation deltas.")
	} else {
		t.Log("J: in-process wall times only; Linux VmHWM unavailable")
	}
	for _, c := range profileContracts {
		if c.mask == Temporal || c.mask == Full || c.mask == Full|Reply {
			measureSeries(t, c.name, measurePlan{Profile: c.mask, Quotient: true})
			measureEvidence(t, c.name, c.mask)
		}
	}
	t.Logf("J: total includes internal graph replay; confirmed_total also includes emitted-model replay of each failure and lifting if needed. Declared=[1 2 1 1]; sweep base 3, %v least significant first (none=0 WF=1 SF=2). E=EXHAUSTIVE C=COUNTEREXAMPLE", temporalActions)
	for _, n := range []int{1, 81} {
		direct, a := measureSeries(t, fmt.Sprintf("direct/%d", n), measurePlan{Profile: Temporal, Queries: n})
		quotient, b := measureSeries(t, fmt.Sprintf("quotient/%d", n), measurePlan{Profile: Temporal, Queries: n, Quotient: true})
		good := strings.Count(direct, "E")
		if direct != quotient || len(direct) != n || n == 1 && good != 1 || n == 81 && good != 8 {
			t.Fatalf("%d fairness checks: direct=%s quotient=%s", n, direct, quotient)
		}
		t.Logf("J Temporal %d/%d identical verdicts %s (E=%d C=%d); setup-inclusive medians direct=%v quotient=%v", len(direct), n, direct, good, n-good, a, b)
	}
}
