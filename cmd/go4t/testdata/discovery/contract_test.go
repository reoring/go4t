// Private experiments for ADR 0054. No production package imports this code.
package discovery

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type vector []int64

type model struct {
	fields []string
	start  vector
	events []string
	deltas []vector // deltas[event][field]; every event is enabled
}

func (m model) rectangular() bool {
	n := len(m.fields)
	if n == 0 || len(m.start) != n || len(m.events) == 0 || len(m.deltas) != len(m.events) {
		return false
	}
	for _, d := range m.deltas {
		if len(d) != n {
			return false
		}
	}
	return true
}

func requests(broken bool) model {
	m := model{
		[]string{"issued", "pending", "completed", "cancelled"}, vector{0, 0, 0, 0},
		[]string{"Issue", "Complete", "Cancel", "Retry"},
		[]vector{{1, 1, 0, 0}, {0, -1, 1, 0}, {0, -1, 0, 1}, {0, 0, 0, 0}},
	}
	if broken {
		m.deltas[3][2]++
	}
	return m
}

func dot(a, b vector) int64 {
	if len(a) != len(b) {
		panic("dimension mismatch")
	}
	var result int64
	for i, x := range a {
		result += x * b[i]
	}
	return result
}

// directions visits each nonzero bounded coefficient vector once up to
// sign. Never divide by common factors: even factors are not units. The
// visitor borrows c until it returns; returning false stops the search.
func directions(n int, bound int64, visit func(c vector, width int) bool) {
	c := make(vector, n)
	var walk func(int, int) bool
	walk = func(i, width int) bool {
		if i == n {
			return width == 0 || visit(c, width)
		}
		c[i] = 0
		if !walk(i+1, width) {
			return false
		}
		for x := int64(1); x <= bound; x++ {
			c[i] = x
			if !walk(i+1, width+1) {
				return false
			}
			if width > 0 {
				c[i] = -x
				if !walk(i+1, width+1) {
					return false
				}
			}
		}
		return true
	}
	walk(0, 0)
}

func literal(x int64) string {
	if x == math.MinInt64 {
		return "(-9223372036854775807 - 1)"
	}
	if x < 0 {
		return "(" + strconv.FormatInt(x, 10) + ")"
	}
	return strconv.FormatInt(x, 10)
}

func (m model) source() string {
	var b strings.Builder
	fields, start := make([]string, len(m.fields)), make([]string, len(m.fields))
	for i, f := range m.fields {
		fields[i], start[i] = f+": Int", literal(m.start[i])
	}
	fmt.Fprintf(&b, "package discovery\ntype State = {%s}\ntype Event = %s\n", strings.Join(fields, ", "), strings.Join(m.events, " | "))
	fmt.Fprintf(&b, "func initial() State { State(%s) }\nfunc step(s State, e Event) State {\n  match e {\n", strings.Join(start, ", "))
	for i, e := range m.events {
		var updates []string
		for j, d := range m.deltas[i] {
			if d != 0 {
				f := m.fields[j]
				updates = append(updates, f+": s."+f+" + "+literal(d))
			}
		}
		fmt.Fprintf(&b, "    %s => s", e)
		if len(updates) > 0 {
			fmt.Fprintf(&b, "{%s}", strings.Join(updates, ", "))
		}
		b.WriteByte('\n')
	}
	return b.String() + "  }\n}\n"
}

func (m model) observation(c vector) string {
	var terms []string
	for i, a := range c {
		if a != 0 {
			terms = append(terms, literal(a)+" * s."+m.fields[i])
		}
	}
	return "func measure(s State) Int { " + strings.Join(terms, " + ") + " }\n"
}

func (m model) cases() string {
	return "match e { " + strings.Join(m.events, " | ") + " => refl }"
}

// Full, canonical checker input. Do not silently rebase an old initial level
// onto a different initial state when comparing versions.
func (m model) certificate(c vector) string {
	return m.source() + m.observation(c) +
		"law level() { measure(initial()) == " + literal(dot(c, m.start)) + " } proof { refl }\n" +
		"law conserved(s State, e Event) { measure(step(s, e)) == measure(s) } proof { " + m.cases() + " }\n"
}

var cli string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "go4t-discovery-")
	if err != nil {
		panic(err)
	}
	cli = filepath.Join(dir, "go4t")
	build := exec.Command("go", "build", "-o", cli, "../..")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		os.RemoveAll(dir)
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// Run the baseline checker without solver access. Infrastructure errors are
// fatal; callers must identify the specific failed law on a negative test.
func checkGT(t *testing.T, text string) (string, int) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "model.gt")
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, "check", file)
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(file))
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	if e, ok := err.(*exec.ExitError); ok && e.ExitCode() == 1 {
		return string(out), 1
	}
	t.Fatalf("checker: %v: %s", err, out)
	return "", -1
}
