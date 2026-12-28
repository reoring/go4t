package example_test

import (
	"testing"

	"github.com/reoring/go4t/controller/example/web"
)

func TestWebIntent(t *testing.T) {
	for _, tc := range []struct {
		observation web.Observation
		want        web.Intent
	}{
		{web.Observation{Suspended: false, DatabaseReady: false, SecretReady: false}, web.IntentWaitDatabase},
		{web.Observation{Suspended: false, DatabaseReady: false, SecretReady: true}, web.IntentWaitDatabase},
		{web.Observation{Suspended: false, DatabaseReady: true, SecretReady: false}, web.IntentWaitSecret},
		{web.Observation{Suspended: false, DatabaseReady: true, SecretReady: true}, web.IntentMaintain},
		{web.Observation{Suspended: true, DatabaseReady: false, SecretReady: false}, web.IntentPause},
		{web.Observation{Suspended: true, DatabaseReady: false, SecretReady: true}, web.IntentPause},
		{web.Observation{Suspended: true, DatabaseReady: true, SecretReady: false}, web.IntentPause},
		{web.Observation{Suspended: true, DatabaseReady: true, SecretReady: true}, web.IntentPause},
	} {
		if got := web.IntentFn(tc.observation); got != tc.want {
			t.Errorf("IntentFn(%+v) = %v, want %v", tc.observation, got, tc.want)
		}
	}
}

func TestWebDecide(t *testing.T) {
	check := func(f web.Facts, action web.Action, reason web.Reason, health web.Health) {
		t.Helper()
		got := web.Decide(f)
		if got.Action != action || got.Reason != reason || (reason != web.ReasonNoReason && got.Health != health) {
			t.Errorf("Decide(%+v) = %+v, want %v/%v/%v", f, got, action, reason, health)
		}
	}
	check(web.Facts{Deleting: true, Suspended: true, StatusChanged: true}, web.ActionNoop, web.ReasonNoReason, web.HealthIndeterminate)
	check(web.Facts{StatusChanged: true}, web.ActionPublish, web.ReasonInvalidSpec, web.HealthUnhealthy)
	check(web.Facts{Valid: true, Suspended: true}, web.ActionNoop, web.ReasonSuspended, web.HealthIndeterminate)
	f := web.Facts{Valid: true}
	check(f, web.ActionReadDatabase, web.ReasonNoReason, web.HealthIndeterminate)
	f.Database = web.DependencyReady
	check(f, web.ActionReadSecret, web.ReasonNoReason, web.HealthIndeterminate)
	f.Secret = web.DependencyReplaced
	check(f, web.ActionNoop, web.ReasonSecretReplaced, web.HealthUnhealthy)
	f.Database = web.DependencyMissing
	check(f, web.ActionNoop, web.ReasonDatabaseMissing, web.HealthUnhealthy)
	f.Database, f.Secret = web.DependencyReady, web.DependencyReady
	check(f, web.ActionReadChildren, web.ReasonNoReason, web.HealthIndeterminate)

	// A later blocker prevents an earlier repair; a status delta precedes
	// every write but cannot starve the selected action once published.
	f.ConfigMap, f.Deployment, f.Service = web.ChildDrifted, web.ChildTerminating, web.ChildBlocked
	check(f, web.ActionNoop, web.ReasonChildTerminating, web.HealthUnhealthy)
	f.Deployment = web.ChildAbsent
	check(f, web.ActionNoop, web.ReasonChildBlocked, web.HealthUnhealthy)
	f.Service, f.StatusChanged = web.ChildAbsent, true
	check(f, web.ActionPublish, web.ReasonProgressing, web.HealthUnhealthy)
	f.StatusChanged = false
	check(f, web.ActionSyncConfigMap, web.ReasonProgressing, web.HealthUnhealthy)
	f.ConfigMap = web.ChildCurrent
	check(f, web.ActionSyncDeployment, web.ReasonProgressing, web.HealthUnhealthy)
	f.Deployment = web.ChildCurrent
	check(f, web.ActionSyncService, web.ReasonProgressing, web.HealthUnhealthy)
	f.Service = web.ChildCurrent
	check(f, web.ActionNoop, web.ReasonRollingOut, web.HealthUnhealthy)
	f.Available, f.StatusChanged = true, true
	check(f, web.ActionPublish, web.ReasonSynchronized, web.HealthHealthy)
	f.StatusChanged = false
	check(f, web.ActionNoop, web.ReasonSynchronized, web.HealthHealthy)
}
