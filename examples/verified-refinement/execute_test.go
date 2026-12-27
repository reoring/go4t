package refinement

import (
	"slices"
	"testing"

	"example.com/refinement/model_gen"
)

type recordingClient struct {
	version, later    int64
	granted, afterSQL bool
	calls             []model.Call
}

func (c *recordingClient) ReadPod() int64 {
	v := c.version
	c.calls = append(c.calls, model.CallPodRead{Version: v})
	c.version = c.later
	return v
}

func (c *recordingClient) CheckGrant() bool {
	c.calls = append(c.calls, model.CallGrantChecked{Allowed: c.granted})
	return c.granted
}

func (c *recordingClient) ExecuteSQL(version int64) {
	c.calls = append(c.calls, model.CallSQLExecuted{Version: version})
	c.granted = c.afterSQL
}

func (c *recordingClient) OpenConnection(version int64) {
	c.calls = append(c.calls, model.CallConnectionOpened{Version: version})
}

func TestPlans(t *testing.T) {
	const latest = 8
	allow := model.CallGrantChecked{Allowed: true}
	deny := model.CallGrantChecked{Allowed: false}
	sql := model.CallSQLExecuted{Version: latest}
	open := model.CallConnectionOpened{Version: latest}
	for _, pod := range []struct {
		name   string
		stable bool
		first  int64
	}{
		{"stable", true, latest},
		{"changed", false, 7},
		{"same-without-guarantee", false, latest},
	} {
		for _, grant := range []struct {
			name              string
			granted, afterSQL bool
			result            model.Outcome
			effects           []model.Call
		}{
			{"denied", false, true, model.OutcomeClosed{}, []model.Call{deny}},
			{"revoked", true, false, model.OutcomeProvisioned{Version: latest}, []model.Call{allow, sql, deny}},
			{"allowed", true, true, model.OutcomeOpened{Version: latest}, []model.Call{allow, sql, allow, open}},
		} {
			t.Run(pod.name+"/"+grant.name, func(t *testing.T) {
				o := model.Observation{Granted: grant.granted, AfterSQL: grant.afterSQL}
				if pod.stable {
					o.Pod = model.PodReadsStable{Version: pod.first}
				} else {
					o.Pod = model.PodReadsMayChange{First: pod.first, Later: latest}
				}
				measure := func(name string, run func(Client) model.Outcome, prediction model.Execution, once bool) int {
					t.Helper()
					c := &recordingClient{version: pod.first, later: latest, granted: grant.granted, afterSQL: grant.afterSQL}
					got := run(c)
					want := []model.Call{model.CallPodRead{Version: pod.first}}
					if !once {
						want = append(want, model.CallPodRead{Version: latest})
					}
					want = append(want, grant.effects...)
					if got != grant.result || !slices.Equal(c.calls, want) {
						t.Fatalf("%s: got %v, %v; want %v, %v", name, got, c.calls, grant.result, want)
					}
					if got != prediction.Result || !slices.Equal(c.calls, prediction.Trace) || int64(len(c.calls)) != model.ApiCalls(prediction) {
						t.Fatalf("%s: measured %v, %v (%d calls); model %v (%d calls)", name, got, c.calls, len(c.calls), prediction, model.ApiCalls(prediction))
					}
					return len(c.calls)
				}
				before := measure("original", Original, model.Original(o), false)
				after := measure("optimized", func(c Client) model.Outcome { return Optimized(c, pod.stable) }, model.Optimized(o), pod.stable)
				t.Logf("client calls: %d -> %d", before, after)
				if after > before || (pod.stable && after >= before) {
					t.Fatalf("call budget exceeded: %d -> %d (stable=%t)", before, after, pod.stable)
				}
			})
		}
	}
}
