package verification

import (
	"testing"
)

func TestGuidedPlansPreserveSharedEdgeGuard(t *testing.T) {
	const history = `//go4t:history DeliveryPath
//go4t:memory memoryStart remember checkStep
//go4t:known known
//go4t:fact receipt 3
//go4t:allowed legal
//go4t:taken credit
//go4t:guide Queue
//go4t:target head
//go4t:maximize length
//go4t:minimize slack
//go4t:campaign DeliveryRequirements
//go4t:check consistent
`
	dir := t.TempDir()
	req := progressResolverRequest(t, dir, progressResolverModel, history+progressResolverPlan)
	p, err := resolveProgress(req)
	if err != nil || p.Allowed != "legal" || p.Taken != "credit" || p.Goal != "goal" || p.Trigger != "head" {
		t.Fatalf("changed progress contract: %+v %v", p, err)
	}
	for _, line := range []string{"//go4t:fact receipt 3", "//go4t:known known", "//go4t:memory memoryStart remember checkStep"} {
		bad := progressResolverRequest(t, dir, progressResolverModel, line+"\n"+progressResolverPlan)
		if _, err := resolveProgress(bad); err == nil {
			t.Fatalf("orphan history selector accepted: %s", line)
		}
	}
}
