package window

import (
	"slices"
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
)

func TestSidebarOpenItemsOfferFilesGitAndSSHHosts(t *testing.T) {
	w := Window{client: &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.TypedTabsV1}}}
	w.state.SSHHosts = []model.SSHHost{
		{ID: "h1", Name: "生产机", Host: "example.invalid"},
		{ID: "h2", Name: "仅文件传输"},
	}
	items := w.sidebarOpenItems(model.Tab{ID: "t1"})
	keys := func(list []ui.MenuItem) []string {
		var out []string
		for _, item := range list {
			if !item.Divider {
				out = append(out, item.Key)
			}
		}
		return out
	}
	if got := keys(items); !slices.Equal(got, []string{"open-files", "open-git", "ssh"}) {
		t.Fatalf("keys = %v", got)
	}
	if got := keys(items[len(items)-1].Children); !slices.Equal(got, []string{"ssh:h1"}) {
		t.Fatalf("ssh hosts = %v", got)
	}
}

func TestSidebarOpenItemsHiddenWithoutCapabilitiesOrHosts(t *testing.T) {
	w := Window{client: &client.Client{}}
	if items := w.sidebarOpenItems(model.Tab{ID: "t1"}); items != nil {
		t.Fatalf("items = %v, want none", items)
	}
}
