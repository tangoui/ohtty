package daemon

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

func TestOpenFTPOnlyHostWithoutTerminal(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		wire, err := listener.Accept()
		if err != nil {
			return
		}
		defer wire.Close()
		_ = wire.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = fmt.Fprint(wire, "220 loopback fixture\r\n")
		commands := bufio.NewScanner(wire)
		for commands.Scan() {
			reply := "502 unsupported"
			command, _, _ := strings.Cut(commands.Text(), " ")
			switch command {
			case "USER":
				reply = "230 fixture authenticated"
			case "FEAT":
				reply = "211 No extensions"
			case "TYPE":
				reply = "200 binary"
			case "PWD":
				reply = "257 \"/\""
			}
			_, _ = fmt.Fprint(wire, reply+"\r\n")
		}
	}()

	db, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	state := model.NewState()
	state.SSHHosts = []model.SSHHost{{ID: "ftp-only", Name: "FTP fixture", FileTransfer: &model.FileTransferConfig{
		Enabled: true, Protocol: model.FTP, Host: "127.0.0.1", User: "fixture", Port: listener.Addr().(*net.TCPAddr).Port,
	}}}
	if err := db.Save(state); err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	d.profile.Root = t.TempDir()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = d.Shutdown(ctx)
	})
	result := d.inspect(t.Context(), ipc.Control{Op: "openRemoteTab", TabKind: model.SFTPTab, SSHHost: model.SSHHost{ID: "ftp-only"}})
	if result.Error != "" || result.SessionID == "" || result.TabID == "" || result.State == nil {
		t.Fatalf("opening a standalone FTP tab: %+v", result)
	}
	tab := result.State.Session(result.SessionID).Tab(result.TabID)
	if tab == nil || tab.Kind != model.SFTPTab || tab.HostID != "ftp-only" || tab.Directory != "/" || len(tab.Panes) != 0 {
		t.Fatalf("FTP tab = %+v", tab)
	}
}

func TestFindRemoteHostUsesSelectedTerminalDirectory(t *testing.T) {
	d := Daemon{state: model.State{Sessions: []model.Session{{ID: "session", Tabs: []model.Tab{{
		ID: "tab", Kind: model.SSHTab, HostID: "ssh",
		Panes: []model.Pane{{ID: "first", CurrentDir: "/first"}, {ID: "selected", CurrentDir: "/from-osc7"}},
	}}}}}, terminals: map[string]*terminal{"selected": {host: &remoteHost{}}}}
	_, host, dir := d.findRemoteHost(ipc.Control{Op: "openRemoteTab", TabKind: model.SFTPTab, SessionID: "session", TabID: "tab", PaneID: "selected"})
	if host != "ssh" || dir != "/from-osc7" {
		t.Fatalf("terminal scope = %q %q", host, dir)
	}
}
