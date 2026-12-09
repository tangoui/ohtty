package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestAIApprovalCardActions(t *testing.T) {
	if got := aiApprovalActions(ipc.AIApproval{ProductionHost: "fixture"}); len(got) != 2 || got[0].key != "deny" || got[1].key != "once" {
		t.Fatalf("production actions: %+v", got)
	}
	if got := aiApprovalActions(ipc.AIApproval{SessionGrant: true}); len(got) != 3 || got[2].key != "session" {
		t.Fatalf("session actions: %+v", got)
	}
}
