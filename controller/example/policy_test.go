package example_test

import (
	"testing"

	"github.com/reoring/go4t/controller/example/message"
	"github.com/reoring/go4t/controller/example/other"
)

func TestDecide(t *testing.T) {
	// Compare both public APIs to the recipe table, not to each other or to
	// numeric tags in the effects library. Their Boolean inputs are opposites.
	for _, row := range []struct {
		messageChild message.Child
		active       message.Action
		bannerChild  other.Child
		enabled      other.Action
	}{
		{message.ChildMissing, message.ActionCreate, other.ChildMissing, other.ActionCreate},
		{message.ChildForeign, message.ActionBlocked, other.ChildForeign, other.ActionBlocked},
		{message.ChildTerminating, message.ActionWait, other.ChildTerminating, other.ActionWait},
		{message.ChildDrifted, message.ActionPatchKey, other.ChildDrifted, other.ActionPatchKey},
		{message.ChildCurrent, message.ActionNoop, other.ChildCurrent, other.ActionNoop},
	} {
		if got := message.Decide(false, row.messageChild); got != row.active {
			t.Errorf("active message, %v: got %v, want %v", row.messageChild, got, row.active)
		}
		if got := message.Decide(true, row.messageChild); got != message.ActionNoop {
			t.Errorf("suspended message, %v: got %v, want Noop", row.messageChild, got)
		}
		if got := other.Decide(true, row.bannerChild); got != row.enabled {
			t.Errorf("enabled banner, %v: got %v, want %v", row.bannerChild, got, row.enabled)
		}
		if got := other.Decide(false, row.bannerChild); got != other.ActionNoop {
			t.Errorf("disabled banner, %v: got %v, want Noop", row.bannerChild, got)
		}
	}
}
