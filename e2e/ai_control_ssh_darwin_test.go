package e2e

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"golang.org/x/crypto/ssh"
)

// The SSH fixture implements only a synthetic shell. It records the terminal
// bytes it receives and emits OSC events without running a local command.
func productionAIFixture(t *testing.T) (model.SSHHost, <-chan string) {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if string(password) != "fixture-password" {
			return nil, fmt.Errorf("fixture password mismatch")
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	input := make(chan string, 8)
	go func() {
		for {
			peer, err := listener.Accept()
			if err != nil {
				return
			}
			go serveProductionAIFixture(peer, config, input)
		}
	}()
	return model.SSHHost{
		ID: "ai-production", Name: "Production fixture", Host: "127.0.0.1",
		Port: listener.Addr().(*net.TCPAddr).Port, User: "fixture", Auth: "password",
		Production: true, IntegrateShell: true, DefaultDir: "/fixture",
	}, input
}

func serveProductionAIFixture(peer net.Conn, config *ssh.ServerConfig, input chan<- string) {
	defer peer.Close()
	_ = peer.SetDeadline(time.Now().Add(55 * time.Second))
	server, channels, requests, err := ssh.NewServerConn(peer, config)
	if err != nil {
		return
	}
	defer server.Close()
	go ssh.DiscardRequests(requests)
	for offered := range channels {
		if offered.ChannelType() != "session" {
			_ = offered.Reject(ssh.UnknownChannelType, "fixture")
			continue
		}
		channel, requests, err := offered.Accept()
		if err == nil {
			go func() {
				defer channel.Close()
				for request := range requests {
					_ = request.Reply(true, nil)
					if request.Type == "exec" || request.Type == "shell" {
						go ssh.DiscardRequests(requests)
						runProductionAIFixture(channel, input)
						return
					}
				}
			}()
		}
	}
}

func runProductionAIFixture(channel ssh.Channel, input chan<- string) {
	const prompt = "\x1b]133;A\a$ \x1b]133;B\a"
	_, _ = io.WriteString(channel, prompt)
	reader := bufio.NewReader(channel)
	var line strings.Builder
	for {
		key, err := reader.ReadByte()
		if err != nil {
			return
		}
		switch key {
		case 3:
			input <- "Ctrl+C"
			line.Reset()
			_, _ = io.WriteString(channel, "\r\n"+prompt)
		case '\r', '\n':
			command := line.String()
			line.Reset()
			input <- command
			_, _ = io.WriteString(channel, "\r\n\x1b]633;E;"+command+"\a\x1b]133;C\afixture SSH output\r\n\x1b]133;D;0\a"+prompt)
		default:
			line.WriteByte(key)
		}
	}
}

func waitProductionAIStage(t *testing.T, call func(ipc.Control) ipc.Result, terminal ipc.Result, stage string) model.SSHStatus {
	t.Helper()
	for deadline := time.Now().Add(9 * time.Second); time.Now().Before(deadline); {
		state := call(ipc.Control{Op: "sshStatus", SessionID: terminal.SessionID, PaneID: terminal.PaneID}).SSH
		if state != nil {
			if state.Stage == stage && (stage == "ready" || state.PromptID != 0) {
				return *state
			}
			if state.Stage == "failed" {
				t.Fatalf("fixture SSH connection: %+v", state)
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("fixture SSH did not reach %s for pane %s", stage, strconv.Quote(terminal.PaneID))
	return model.SSHStatus{}
}
