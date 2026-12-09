package daemon

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/sys/pty"
)

const inventoryTTL = 10 * time.Minute

type inventoryData struct {
	At        time.Time
	Agents    []agent.Inventory
	Scan      ipc.AgentInventoryScan
	LocalPath loginPathRecord
}

type inventoryEntry struct {
	inventoryData
	revision                           uint64
	attempted                          time.Time
	problem                            error
	running, forced, checking, checked bool
	dirty                              bool
	pending                            inventoryJob
}

type inventoryJob struct {
	term                  *terminal
	force, updates, again bool
}

type inventoryCache struct {
	mu       sync.Mutex
	workers  sync.WaitGroup
	ctx      context.Context
	stop     context.CancelFunc
	file     string
	revision uint64
	entries  map[string]*inventoryEntry
	writes   chan struct{}
}

func newInventoryCache(dir string) *inventoryCache {
	ctx, stop := context.WithCancel(context.Background())
	c := &inventoryCache{
		ctx: ctx, stop: stop, file: filepath.Join(dir, "agent-inventory.json"),
		entries: make(map[string]*inventoryEntry), writes: make(chan struct{}, 1),
	}
	if file, err := os.Open(c.file); err == nil {
		var data map[string]inventoryData
		err = json.NewDecoder(io.LimitReader(file, 16<<20)).Decode(&data)
		_ = file.Close()
		if err == nil {
			for host, record := range data {
				if !record.At.IsZero() {
					c.revision++
					c.entries[host] = &inventoryEntry{inventoryData: record, revision: c.revision}
				}
			}
		}
	}
	c.workers.Go(c.persist)
	return c
}

func (c *inventoryCache) persist() {
	for {
		select {
		case <-c.writes:
			c.mu.Lock()
			data := make(map[string]inventoryData, len(c.entries))
			for host, entry := range c.entries {
				if !entry.At.IsZero() {
					data[host] = entry.inventoryData
				}
			}
			c.mu.Unlock()
			if err := writeHostJSON(c.file, data); err != nil {
				log.Printf("save agent inventory: %v", err)
			}
		case <-c.ctx.Done():
			if len(c.writes) == 0 {
				return
			}
		}
	}
}

func (c *inventoryCache) close() {
	c.mu.Lock()
	c.stop()
	c.mu.Unlock()
	c.workers.Wait()
}

func (e *inventoryEntry) snapshot(host string) (ipc.AgentInventoryUpdate, error) {
	return ipc.AgentInventoryUpdate{
		AgentInventoryStatus: ipc.AgentInventoryStatus{
			Host: host, At: e.At, Revision: e.revision,
			Refreshing: e.running, UpdatesChecked: e.checked,
		},
		Agents: e.Agents,
	}, e.problem
}

func (d *Daemon) requestInventory(host string, job inventoryJob) (ipc.AgentInventoryUpdate, error) {
	c := d.inventory
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[host]
	if entry == nil {
		entry = &inventoryEntry{}
		c.entries[host] = entry
	}
	stale := (entry.dirty || time.Since(entry.At) >= inventoryTTL) && time.Since(entry.attempted) >= 5*time.Second
	if c.ctx.Err() == nil && (job.force || job.updates || job.again || stale) {
		if !entry.running {
			d.startInventoryLocked(host, entry, job)
		} else if job.again || job.force && !entry.forced || job.updates && !entry.checking {
			if job.term != nil {
				entry.pending.term = job.term
			}
			entry.pending.again = true
			entry.pending.force = entry.pending.force || job.force
			entry.pending.updates = entry.pending.updates || job.updates || entry.checking
		}
	}
	return entry.snapshot(host)
}

func (d *Daemon) startInventoryLocked(host string, entry *inventoryEntry, job inventoryJob) {
	c := d.inventory
	c.revision++
	entry.revision = c.revision
	entry.running, entry.forced, entry.checking = true, job.force, job.updates
	entry.checked, entry.problem = false, nil
	entry.dirty = false
	entry.attempted = time.Now()
	prior := entry.inventoryData
	started, _ := entry.snapshot(host)
	c.workers.Go(func() {
		d.publishInventory(started, nil)
		data, err := d.scanInventory(c.ctx, host, job, prior)
		c.mu.Lock()
		if c.ctx.Err() != nil {
			c.mu.Unlock()
			return
		}
		entry.running, entry.checked = false, job.updates
		if err != nil {
			entry.problem = err
		} else {
			entry.inventoryData = data
			select {
			case c.writes <- struct{}{}:
			default:
			}
		}
		c.revision++
		entry.revision = c.revision
		if next := entry.pending; next.again {
			entry.pending = inventoryJob{}
			d.startInventoryLocked(host, entry, next)
		}
		update, problem := entry.snapshot(host)
		c.mu.Unlock()
		d.publishInventory(update, problem)
	})
}

func (d *Daemon) scanInventory(ctx context.Context, host string, job inventoryJob, prior inventoryData) (inventoryData, error) {
	var data inventoryData
	var err error
	if host == "local" {
		data, err = d.scanLocalInventory(ctx, job.force, prior)
	} else {
		data, err = scanRemoteInventory(ctx, job.term, job.force, prior)
	}
	if err != nil {
		return inventoryData{}, err
	}
	if host == "local" {
		data.Agents = d.inventoryPreferences(data.Agents)
	}
	if job.updates {
		web := &http.Client{Timeout: 2 * time.Second}
		agent.InventoryWorkers(len(data.Agents), agent.InventoryParallelism(), func(i int) {
			item := &data.Agents[i]
			item.Update = agent.LatestVersion(ctx, web, item.Selected())
		})
	} else {
		updates := make(map[agent.ID]agent.Inventory, len(prior.Agents))
		for _, item := range prior.Agents {
			updates[item.Tool.ID] = item
		}
		for i := range data.Agents {
			item := &data.Agents[i]
			if previous := updates[item.Tool.ID]; previous.Selected().Fingerprint == item.Selected().Fingerprint && previous.Selected().Version == item.Selected().Version {
				item.Update = previous.Update
			}
		}
	}
	data.At = time.Now()
	return data, nil
}

func localInventoryHost(ctx context.Context, refresh bool, previous loginPathRecord) (agent.Host, loginPathRecord, error) {
	host := agentHost()
	if runtime.GOOS != "windows" {
		shell, _ := pty.DefaultShell()
		record, err := loginPathContext(ctx, shell, refresh, previous)
		host.LoginPath = record.Path
		return host, record, err
	}
	return host, loginPathRecord{}, nil
}

func (d *Daemon) scanLocalInventory(ctx context.Context, refresh bool, prior inventoryData) (inventoryData, error) {
	host, path, err := d.inventoryHost(ctx, refresh, prior.LocalPath)
	if err != nil {
		return inventoryData{}, err
	}
	catalog := agent.Catalog()
	items := make([]agent.Inventory, len(catalog))
	agent.InventoryWorkers(len(items), agent.InventoryParallelism(), func(index int) {
		probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		items[index], _ = d.inventoryProbe(probeCtx, host, catalog[index].ID)
	})
	versions := agent.InventoryVersions(items, prior.Scan.Versions, agent.InventoryParallelism(), func(instance agent.Instance) (string, bool) {
		return d.inventoryVersion(ctx, instance)
	})
	return inventoryData{Agents: items, LocalPath: path, Scan: ipc.AgentInventoryScan{Versions: versions}}, ctx.Err()
}

func (d *Daemon) inventoryPreferences(items []agent.Inventory) []agent.Inventory {
	d.mu.Lock()
	preferred := d.state.Settings.AgentPaths
	d.mu.Unlock()
	if len(preferred) == 0 {
		return items
	}
	items = slices.Clone(items)
	for i := range items {
		item := &items[i]
		item.Preferred = preferred[item.Tool.ID]
	}
	return items
}

func (d *Daemon) publishInventory(update ipc.AgentInventoryUpdate, problem error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	update.Problem = i18n.ErrorText(d.state.Settings.Language, problem)
	frame := ipc.Marshal(ipc.AgentInventoryChanged, 0, 0, update.Revision, update)
	for peer, caps := range d.peers {
		if caps&ipc.AgentInventoryV1 != 0 {
			peer.Send(frame)
		}
	}
}

func (d *Daemon) cachedInventory(request ipc.Control, host string, term *terminal) ipc.Result {
	if request.AgentName != "" {
		if _, ok := agent.Lookup(request.AgentName); !ok {
			return fail(ipc.ErrProtocol)
		}
	}
	if host == "" {
		return fail(i18n.NewError("backend.sshTabRequired"))
	}
	update, problem := d.requestInventory(host, inventoryJob{term: term, force: request.Name == "refresh-login-path", updates: request.AgentUpdates})
	update.Problem = i18n.ErrorText(d.language(), problem)
	items := update.Agents
	if request.AgentName != "" {
		items = nil
		for _, item := range update.Agents {
			if item.Tool.ID == request.AgentName {
				items = []agent.Inventory{item}
				break
			}
		}
	}
	return ipc.Result{Agents: items, Inventory: &update.AgentInventoryStatus}
}

func (d *Daemon) startupInventories() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refreshToolInventoryLocked("")
	for _, host := range d.state.SSHHosts {
		d.refreshToolInventoryLocked(host.ID)
	}
}

// The caller holds d.mu. Use a running terminal for the host after its tool
// operation exits, since the operation's SSH connection may already be closed.
func (d *Daemon) refreshToolInventoryLocked(host string) {
	if host == "" {
		d.requestInventory("local", inventoryJob{again: true})
		return
	}
	for _, session := range d.state.Sessions {
		for _, tab := range session.Tabs {
			if tab.Kind != model.SSHTab || tab.HostID != host {
				continue
			}
			for _, pane := range tab.Panes {
				if term := d.terminals[pane.ID]; pane.Status == model.Running && term != nil && term.host != nil {
					d.requestInventory(host, inventoryJob{term: term, again: true})
					return
				}
			}
		}
	}
	// Retry the scan on the next request if the host is currently disconnected.
	d.inventory.mu.Lock()
	if entry := d.inventory.entries[host]; entry != nil {
		entry.attempted = time.Time{}
		entry.dirty = true
	}
	d.inventory.mu.Unlock()
}
