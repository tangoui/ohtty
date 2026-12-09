package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/store"
)

func inventoryFixture(t testing.TB) (*Daemon, *client.Client) {
	t.Helper()
	root, err := os.MkdirTemp("", "oh-inventory-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(profile.Root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := openDaemon(db, nil, ipc.Profile{})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := ipc.Listen(profile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := d.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	go func() {
		if err := d.Serve(listener); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	remote, err := client.Dial(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remote.Close)
	return d, remote
}

func TestAgentInventoryReturnsCacheAndPublishesRefresh(t *testing.T) {
	d, remote := inventoryFixture(t)
	var probes atomic.Int32
	release := make(chan struct{})
	d.inventoryProbe = func(ctx context.Context, host agent.Host, id agent.ID) (agent.Inventory, error) {
		probes.Add(1)
		select {
		case <-ctx.Done():
		case <-release:
		}
		return agent.Probe(ctx, host, id)
	}
	d.inventoryHost = func(context.Context, bool, loginPathRecord) (agent.Host, loginPathRecord, error) {
		return agent.Host{GOOS: runtime.GOOS}, loginPathRecord{}, nil
	}
	request := ipc.Control{Op: "agentInventory", AgentProbe: true}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var initial ipc.Result
	if err := remote.Call(ctx, request, &initial); err != nil {
		t.Fatal(err)
	}
	if initial.Inventory == nil || !initial.Inventory.Refreshing || len(initial.Agents) != 0 {
		t.Fatalf("cold request = %+v", initial)
	}
	close(release)
	awaitInventory(t, ctx, remote)
	var cached ipc.Result
	if err := remote.Call(ctx, request, &cached); err != nil {
		t.Fatal(err)
	}
	if cached.Inventory == nil || cached.Inventory.Refreshing || cached.Inventory.At.IsZero() || len(cached.Agents) != len(agent.Catalog()) {
		t.Fatalf("cached request = %+v", cached)
	}
	if got, want := int(probes.Load()), len(agent.Catalog()); got != want {
		t.Fatalf("probe calls = %d, want %d", got, want)
	}
}

func TestAgentInventoryReusesVersionUntilMtimeChanges(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX executable paths and symlinks")
	}
	d, remote := inventoryFixture(t)
	dir := t.TempDir()
	executable := filepath.Join(dir, "claude")
	if err := os.WriteFile(executable, []byte("version fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	loginDir := t.TempDir()
	if err := os.Symlink(executable, filepath.Join(loginDir, "claude")); err != nil {
		t.Fatal(err)
	}
	d.inventoryHost = func(context.Context, bool, loginPathRecord) (agent.Host, loginPathRecord, error) {
		return agent.Host{GUIPath: dir, LoginPath: loginDir}, loginPathRecord{}, nil
	}
	var versions atomic.Int32
	d.inventoryVersion = func(context.Context, agent.Instance) (string, bool) {
		versions.Add(1)
		return "1.2.3", true
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	refresh := func(want int) {
		t.Helper()
		err := remote.Call(ctx, ipc.Control{Op: "agentInventory", Name: "refresh-login-path", AgentProbe: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		update := awaitInventory(t, ctx, remote)
		matched := 0
		for _, item := range update.Agents {
			if item.Tool.Program == "claude" {
				if item.GUI.Version != "1.2.3" || item.Login.Version != "1.2.3" {
					t.Fatalf("version of %s = %+v", item.Tool.ID, item)
				}
				matched++
			}
		}
		if matched != 2 {
			t.Fatalf("claude catalog entries = %d", matched)
		}
		if got := int(versions.Load()); got != want {
			t.Fatalf("version executions = %d, want %d", got, want)
		}
	}
	refresh(1)
	refresh(1)
	mtime := time.Now().Add(time.Minute)
	if err := os.Chtimes(executable, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	refresh(2)

	file := d.inventory.file
	if err := d.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var records map[string]inventoryData
	if err := json.Unmarshal(data, &records); err != nil {
		t.Fatal(err)
	}
	reopened := newInventoryCache(filepath.Dir(file))
	defer reopened.close()
	record := reopened.entries["local"]
	if record == nil || len(record.Agents) != len(agent.Catalog()) || len(record.Scan.Versions) != 1 ||
		!record.At.Equal(records["local"].At) {
		t.Fatalf("reopened local cache = %+v", record)
	}
}

func awaitInventory(t testing.TB, ctx context.Context, remote *client.Client) ipc.AgentInventoryUpdate {
	t.Helper()
	for {
		select {
		case <-remote.InventoryChanges():
			for _, update := range remote.TakeInventoryChanges() {
				if update.Host == "local" && !update.Refreshing {
					if update.Problem != "" {
						t.Fatal(update.Problem)
					}
					return update
				}
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func BenchmarkAgentInventoryCachedIPC(b *testing.B) {
	d, remote := inventoryFixture(b)
	d.inventoryHost = func(context.Context, bool, loginPathRecord) (agent.Host, loginPathRecord, error) {
		return agent.Host{GOOS: runtime.GOOS}, loginPathRecord{}, nil
	}
	request := ipc.Control{Op: "agentInventory", AgentProbe: true}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := remote.Call(ctx, request, nil); err != nil {
		b.Fatal(err)
	}
	awaitInventory(b, ctx, remote)
	for b.Loop() {
		var cached ipc.Result
		if err := remote.Call(ctx, request, &cached); err != nil {
			b.Fatal(err)
		}
		if len(cached.Agents) != len(agent.Catalog()) {
			b.Fatal("missing cached catalog")
		}
	}
	if b.Elapsed()/time.Duration(b.N) >= 5*time.Millisecond {
		b.Fatal("average cache hit took at least 5 ms")
	}
}
