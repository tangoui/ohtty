package agenthook

import (
	"testing"

	agentcatalog "github.com/tangoui/ohtty/internal/core/agent"
)

// Every agent ohtty installs hooks for must have its reports accepted.
func TestHookAlertsMatchTheCatalog(t *testing.T) {
	for agent := range hookAlerts {
		if item, ok := agentcatalog.Lookup(agentcatalog.ID(agent)); !ok || !item.HasHooks {
			t.Errorf("%s: in catalog %v, HasHooks %v", agent, ok, item.HasHooks)
		}
	}
}
