package appenv

import "testing"

func TestLegacyVariableFallback(t *testing.T) {
	env := []string{"OHSSH_PANE_ID=legacy"}
	if got := FromList(env, "PANE_ID"); got != "legacy" {
		t.Fatalf("legacy fallback = %q", got)
	}
	env = append(env, "OHTTY_PANE_ID=new", "OHTTY_PANE_ID=")
	if got := FromList(env, "PANE_ID"); got != "" {
		t.Fatalf("explicitly empty new variable fell back: %q", got)
	}
}
