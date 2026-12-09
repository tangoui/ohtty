package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"golang.org/x/crypto/ssh"
)

func gitWriteSSHFixture(t *testing.T, legacy bool) *ssh.Client {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		server, channels, requests, err := ssh.NewServerConn(conn, config)
		if err != nil {
			t.Error(err)
			return
		}
		defer server.Close()
		go ssh.DiscardRequests(requests)
		for pending := range channels {
			channel, requests, err := pending.Accept()
			if err != nil {
				return
			}
			go func() {
				defer channel.Close()
				request, ok := <-requests
				if !ok {
					return
				}
				var command struct{ Command string }
				valid := request.Type == "exec" && ssh.Unmarshal(request.Payload, &command) == nil && command.Command == "ohtty git-write-helper"
				_ = request.Reply(valid, nil)
				if !valid || legacy {
					return
				}
				caps, err := ipc.GitHelperWelcome(channel, channel)
				if err != nil || caps&ipc.SSHGitWriteV1 == 0 {
					return
				}
				read := func() (ipc.Frame, error) { return ipc.ReadFrame(channel, ipc.MaxFrame) }
				first, err := read()
				if err != nil {
					return
				}
				send := func(f ipc.Frame) error { return ipc.WriteFrame(channel, f) }
				_ = ipc.ServeRemoteGitWrite(t.Context(), first, read, send, func(_ context.Context, tool ipc.RemoteTool, content io.Reader, _ ipc.GitWritePrepare) ipc.GitWriteResult {
					decoded, err := io.ReadAll(content)
					if err != nil || tool.Directory != "/fixture" || !bytes.Equal(tool.GitWrite.Paths[0], []byte("-name\n")) {
						return ipc.GitWriteResult{Status: ipc.GitWriteFailure}
					}
					return ipc.GitWriteResult{Status: ipc.GitWriteSuccess, Stdout: decoded}
				})
			}()
		}
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{
		User: "fixture", HostKeyCallback: ssh.FixedHostKey(signer.PublicKey()), Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestSSHGitWriteCapability(t *testing.T) {
	process := &Process{target: gitWriteSSHFixture(t, false)}
	if caps, err := process.GitWriteCapabilities(t.Context()); err != nil || caps&ipc.SSHGitWriteV1 == 0 {
		t.Fatalf("current helper capability = %d, %v", caps, err)
	}
	process.mu.Lock()
	process.target = gitWriteSSHFixture(t, true)
	process.mu.Unlock()
	if caps, err := process.GitWriteCapabilities(t.Context()); err != nil || caps&ipc.SSHGitWriteV1 != 0 {
		t.Fatalf("reconnected legacy helper capability = %d, %v", caps, err)
	}
	result, err := process.GitWrite(t.Context(), "/fixture", ipc.GitWriteRequest{}, nil, nil)
	if err != nil || result.Status != ipc.GitWriteReadOnly {
		t.Fatalf("legacy result = %+v, %v", result, err)
	}
}

func TestSSHGitWriteRoundTrip(t *testing.T) {
	process := &Process{target: gitWriteSSHFixture(t, false)}
	data := bytes.Repeat([]byte("abcd"), (3<<20)/4)
	result, err := process.GitWrite(t.Context(), "/fixture", ipc.GitWriteRequest{
		Action: ipc.GitStage, Paths: [][]byte{[]byte("-name\n")}, ContentBytes: int64(len(data)),
	}, bytes.NewReader(data), nil)
	if err != nil || result.Status != ipc.GitWriteSuccess || !bytes.Equal(result.Stdout, data) {
		t.Fatalf("roundtrip = %s, %d bytes, %v", result.Status, len(result.Stdout), err)
	}
}
