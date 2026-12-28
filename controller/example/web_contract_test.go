package example_test

import (
	"testing"

	"github.com/reoring/go4t/controller/example/web"
)

// Exercise the public Go decision directly, including inconsistent snapshots
// that the current reader happens not to produce. The oracle describes the
// safety boundary and required progress, not the generated plan's call order.
func TestWebDecisionProduct(t *testing.T) {
	deps := [...]web.Dependency{web.DependencyUnread, web.DependencyMissing, web.DependencyReplaced, web.DependencyPending, web.DependencyReady}
	children := [...]web.Child{web.ChildUnseen, web.ChildAbsent, web.ChildBlocked, web.ChildTerminating, web.ChildDrifted, web.ChildCurrent}
	for flags := range 32 {
		f := web.Facts{Deleting: flags&1 != 0, Valid: flags&2 != 0, Suspended: flags&4 != 0, Available: flags&8 != 0, StatusChanged: flags&16 != 0}
		for _, f.Database = range deps {
			for _, f.Secret = range deps {
				for _, f.ConfigMap = range children {
					for _, f.Deployment = range children {
						for _, f.Service = range children {
							assertWebDecision(t, f, web.Decide(f))
						}
					}
				}
			}
		}
	}
}

func assertWebDecision(t *testing.T, f web.Facts, got web.Decision) {
	if f.Deleting {
		if got.Action != web.ActionNoop || got.Reason != web.ReasonNoReason {
			t.Fatalf("deletion reached a live effect: %+v -> %+v", f, got)
		}
		return
	}
	eligible := f.Valid && !f.Suspended && f.Database == web.DependencyReady && f.Secret == web.DependencyReady
	allCurrent := f.ConfigMap == web.ChildCurrent && f.Deployment == web.ChildCurrent && f.Service == web.ChildCurrent
	ready := eligible && allCurrent && f.Available
	if (got.Health == web.HealthHealthy) != ready || (got.Reason == web.ReasonSynchronized) != ready {
		t.Fatalf("readiness does not match the observed generation and projections: %+v -> %+v", f, got)
	}
	if got.Reason == web.ReasonNoReason {
		if !f.Valid || f.Suspended {
			t.Fatalf("unnecessary observation: %+v -> %+v", f, got)
		}
		switch got.Action {
		case web.ActionReadDatabase:
			if f.Database == web.DependencyUnread {
				return
			}
		case web.ActionReadSecret:
			if f.Secret == web.DependencyUnread {
				return
			}
		case web.ActionReadChildren:
			if eligible && (f.ConfigMap == web.ChildUnseen || f.Deployment == web.ChildUnseen || f.Service == web.ChildUnseen) {
				return
			}
		}
		t.Fatalf("no progress from observation: %+v -> %+v", f, got)
	}
	if f.StatusChanged {
		if got.Action != web.ActionPublish {
			t.Fatalf("did not publish changed status first: %+v -> %+v", f, got)
		}
		return
	}
	want := web.ActionNoop
	if eligible {
		for _, item := range [...]struct {
			child  web.Child
			action web.Action
		}{
			{f.ConfigMap, web.ActionSyncConfigMap},
			{f.Deployment, web.ActionSyncDeployment},
			{f.Service, web.ActionSyncService},
		} {
			if item.child == web.ChildBlocked || item.child == web.ChildTerminating || item.child == web.ChildUnseen {
				want = web.ActionNoop
				break
			}
			if want == web.ActionNoop && item.child != web.ChildCurrent {
				want = item.action
			}
		}
	}
	if got.Action != want {
		t.Fatalf("want %v: %+v -> %+v", want, f, got)
	}
}
