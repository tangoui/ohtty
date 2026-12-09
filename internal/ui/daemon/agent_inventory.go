package daemon

import (
	"context"
	"net/http"
	"runtime"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/sys/pty"
)

func (d *Daemon) agentInventory(request ipc.Control) ipc.Result {
	host := agentHost()
	shell, _ := pty.DefaultShell()
	if runtime.GOOS != "windows" {
		var err error
		host.LoginPath, err = loginPath(shell, request.Name == "refresh-login-path")
		if err != nil {
			return fail(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	host.Version = request.AgentProbe
	preferred := d.State().Settings.AgentPaths
	web := &http.Client{Timeout: 2 * time.Second}
	catalog := agent.Catalog()
	if request.AgentName != "" {
		item, ok := agent.Lookup(request.AgentName)
		if !ok {
			return fail(ipc.ErrProtocol)
		}
		catalog = []agent.Descriptor{item}
	}
	results := make([]agent.Inventory, len(catalog))
	var work sync.WaitGroup
	for start := 0; start < len(catalog); start += 6 {
		for index := start; index < min(start+6, len(catalog)); index++ {
			work.Go(func() {
				inventory, _ := agent.Probe(ctx, host, catalog[index].ID)
				inventory.Preferred = preferred[catalog[index].ID]
				if request.AgentUpdates {
					inventory.Update = agent.LatestVersion(ctx, web, inventory.Selected())
				}
				results[index] = inventory
			})
		}
		work.Wait()
	}
	return ipc.Result{Agents: results}
}
