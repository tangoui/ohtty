package daemon

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestGitWriteNegotiation(t *testing.T) {
	profile, err := ipc.NewProfile(filepath.Join(t.TempDir(), "p"))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := ipc.Listen(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	d := openAITestDaemon(t, t.TempDir())
	go d.Serve(listener)
	conn, err := ipc.Dial(t.Context(), profile)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := ipc.ClientHandshake(conn, ipc.Hello{Min: 2, Max: 2, Capabilities: ipc.GitV1}); err != nil {
		t.Fatal(err)
	}
	frame := ipc.Marshal(ipc.Request, 1, 0, 0, ipc.Control{Op: "gitWrite", GitWrite: &ipc.GitWriteRequest{ContentBytes: 1}})
	if err := ipc.WriteFrame(conn, frame); err != nil {
		t.Fatal(err)
	}
	reply, err := ipc.ReadFrame(conn, ipc.MaxFrame)
	var got ipc.Result
	if err != nil || reply.ID != 1 || ipc.Decode(reply.Payload, &got) != nil || got.Error != ipc.ErrProtocol.Error() {
		t.Fatalf("legacy write reply = %+v, %v", got, err)
	}
}

func TestGitWriteSerialAndEnvironment(t *testing.T) {
	dir, other := gitFixture(t), gitFixture(t)
	ctx := t.Context()
	repo, err := openGitWriteRepo(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, dir, "commit", "--allow-empty", "-m", "Initial")
	linked := filepath.Join(t.TempDir(), "linked")
	fixtureGit(t, dir, "worktree", "add", "-b", "linked", linked)
	same, err := openGitWriteRepo(ctx, linked)
	if err != nil {
		t.Fatal(err)
	}
	separate, err := openGitWriteRepo(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := repo.lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	blocked, stop := context.WithTimeout(ctx, 200*time.Millisecond)
	defer stop()
	wait := make(chan error, 1)
	go func() {
		release, err := same.lock(blocked)
		if err == nil {
			release()
		}
		wait <- err
	}()
	read, err := openGit(blocked, dir)
	if err != nil || !read.exists {
		t.Fatalf("read during write = %+v, %v", read, err)
	}
	release, err := separate.lock(blocked)
	if err != nil {
		t.Fatalf("independent repo lock: %v", err)
	}
	release()
	if err := <-wait; err != context.DeadlineExceeded {
		t.Fatalf("linked repository acquired lock: %v", err)
	}

	if runtime.GOOS == "windows" {
		return
	}
	t.Setenv("CLAUDECODE", "nested")
	t.Setenv("SSH_AUTH_SOCK", filepath.Join(t.TempDir(), "fixture.sock"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(t.TempDir(), "wrong-index"))
	hook := "#!/bin/sh\nprintf '%s|%s|%s|%s|%s\\n' \"$GIT_TERMINAL_PROMPT\" \"$CLAUDECODE\" \"$SSH_AUTH_SOCK\" \"$(git config user.name)\" \"$GIT_INDEX_FILE\"\nyes x | head -c 1200000\nexit 1\n"
	if err := os.WriteFile(filepath.Join(repo.commonDir, "hooks", "pre-commit"), []byte(hook), 0700); err != nil {
		t.Fatal(err)
	}
	starts := 0
	repo.onStart = func() { starts++ }
	got := repo.run(ctx, nil, "commit", "--allow-empty", "-m", "test")
	want := []byte("0||" + os.Getenv("SSH_AUTH_SOCK") + "|Fixture|.git/index\n")
	if got.Status != ipc.GitWriteFailure || !got.Truncated || !bytes.HasPrefix(got.Stderr, want) || starts != 1 {
		t.Fatalf("hook result = %s, truncated %v, start %d, stderr prefix %q (length %d)", got.Status, got.Truncated, starts, got.Stderr[:min(160, len(got.Stderr))], len(got.Stderr))
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	got = repo.run(cancelled, nil, "status")
	if got.Status != ipc.GitWriteCancelled || starts != 1 {
		t.Fatalf("cancel before launch = %+v, starts %d", got, starts)
	}
}

func TestGitWriteBody(t *testing.T) {
	payload := bytes.Repeat([]byte("body"), (3<<20)/4)
	body, err := ipc.NewGitWriteBody(t.TempDir(), int64(len(payload)))
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	sequence := uint64(0)
	for offset := 0; offset < len(payload); offset += ipc.InspectionChunk {
		part := payload[offset:min(offset+ipc.InspectionChunk, len(payload))]
		done, err := body.Accept(ipc.Frame{Kind: ipc.GitWriteData, ID: 1, Sequence: sequence, Payload: part})
		if done || err != nil {
			t.Fatalf("chunk %d = %v, %v", sequence, done, err)
		}
		sequence++
	}
	done, err := body.Accept(ipc.Frame{Kind: ipc.GitWriteData, ID: 1, Sequence: sequence})
	if !done || err != nil {
		t.Fatalf("upload EOF = %v, %v", done, err)
	}
	data := make([]byte, len(payload))
	if n, err := body.Read(data); err != nil || n != len(payload) || !bytes.Equal(data, payload) {
		t.Fatalf("stored upload = %d, %v", n, err)
	}

	incomplete, err := ipc.NewGitWriteBody(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer incomplete.Close()
	if done, err := incomplete.Accept(ipc.Frame{Kind: ipc.GitWriteData, ID: 2}); done || err == nil {
		t.Fatalf("incomplete upload EOF = %v, %v", done, err)
	}

	if runtime.GOOS != "windows" {
		repo, err := openGitWriteRepo(t.Context(), gitFixture(t))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo.commonDir, "hooks", "pre-commit"), []byte("#!/bin/sh\nsleep 60\n"), 0700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		repo.onStart = func() { time.AfterFunc(100*time.Millisecond, cancel) }
		defer cancel()
		start := time.Now()
		result := repo.run(ctx, nil, "commit", "--allow-empty", "-m", "cancel")
		if result.Status != ipc.GitWriteCancelled || time.Since(start) > 3*time.Second {
			t.Fatalf("running cancellation = %+v, took %s", result, time.Since(start))
		}
	}
}
