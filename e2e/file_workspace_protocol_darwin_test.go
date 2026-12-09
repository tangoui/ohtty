package e2e

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func TestE2EFileWorkspaceProtocol(t *testing.T) {
	profileDir, _, conn := workspaceFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	dir := t.TempDir()
	file := filepath.Join(dir, "document.txt")
	if err := os.WriteFile(file, []byte(strings.Repeat("needle\n", 200)), 0600); err != nil {
		t.Fatal(err)
	}
	var session ipc.Result
	if err := conn.Call(ctx, ipc.Control{Op: "create", Dir: dir, Command: model.Command{Kind: model.Shell}}, &session); err != nil {
		t.Fatal(err)
	}
	if err := conn.Call(ctx, ipc.Control{Op: "gitWatch"}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-conn.GitUpdates():
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	read := ipc.Control{Op: "openDocument", SessionID: session.SessionID, Inspect: ipc.InspectionRequest{
		Path: []byte("document.txt"), Root: dir, UseSessionDir: true,
	}}
	var before ipc.Result
	if err := conn.Call(ctx, read, &before); err != nil || before.Inspect == nil || before.Inspect.File == nil {
		t.Fatalf("open = %+v, %v", before.Inspect, err)
	}
	profile, err := ipc.NewProfile(profileDir)
	if err != nil {
		t.Fatal(err)
	}
	searchConn, err := client.Dial(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	var found ipc.Result
	streams := 0
	search := read
	search.Op, search.Inspect.Query, search.Inspect.Path = "findInFiles", "needle", nil
	err = searchConn.SearchWorkspaceFiles(ctx, search, &found, func(batch []ipc.FileMatch) { streams += len(batch) })
	searchConn.Close()
	if err != nil || found.Inspect == nil || found.Inspect.Search == nil || !found.Inspect.Search.Limited ||
		len(found.Inspect.Search.Matches) != 120 || streams != 120 {
		t.Fatalf("search response %t, streamed %d, error %v", found.Inspect != nil, streams, err)
	}

	save := read
	save.Op = "saveDocument"
	save.Inspect.DocumentRevision = before.Inspect.File.Revision
	save.Inspect.DocumentData = bytes.Repeat([]byte("edited line\n"), 350_000)
	var after ipc.Result
	if err := conn.Call(ctx, save, &after); err != nil || after.Inspect == nil || after.Inspect.File == nil ||
		after.Inspect.FileConflict || !bytes.Equal(after.Inspect.File.Data, save.Inspect.DocumentData) {
		t.Fatalf("large save response %t, error %v", after.Inspect != nil, err)
	}
	select {
	case versions := <-conn.GitUpdates():
		if versions[session.SessionID] == 0 {
			t.Fatalf("no Git update for %s", session.SessionID)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	disk, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(disk, save.Inspect.DocumentData) {
		t.Fatalf("disk has %d bytes: %v", len(disk), err)
	}
}
