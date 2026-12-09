package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestFTPRejectsCommandSeparators(t *testing.T) {
	files := NewFTPFiles(model.FileTransferConfig{Protocol: model.FTP, Host: "127.0.0.1", Port: 21, User: "fixture"}, "bad\r\nPASS password", nil)
	defer files.Close()
	if _, err := files.RemoteFileContext(context.Background(), "root", ipc.RemoteTool{}); err == nil || err.Error() != "FTP 登录凭据含有无效字符" {
		t.Fatalf("invalid password: %v", err)
	}
}

func TestFTPLoopbackTransfers(t *testing.T) {
	for _, protocol := range []string{model.FTP, model.FTPS} {
		t.Run(protocol, func(t *testing.T) {
			server := newFakeFTPServer(t, "ftp-user", "fixture-password", protocol == model.FTPS)
			host, port := server.addr()
			config := model.FileTransferConfig{Protocol: protocol, Host: host, Port: port, User: "ftp-user", TLSServerName: "localhost"}
			dial := (&net.Dialer{}).DialContext
			clientTLS := &tls.Config{RootCAs: server.roots}
			ctx, cancel := context.WithCancel(t.Context())
			files := &FileService{ctx: ctx, cancel: cancel, tools: newRemoteTools(), open: func(ctx context.Context) (fileClient, error) {
				return openFTP(ctx, config, "fixture-password", dial, clientTLS)
			}}
			defer files.Close()
			op := func(operation, name, newName string) *ipc.InspectionResult {
				t.Helper()
				result, err := files.RemoteFile(operation, ipc.RemoteTool{Directory: "/", Path: []byte(name), NewName: newName})
				if err != nil {
					t.Fatalf("%s %q: %v", operation, name, err)
				}
				return result
			}
			if root := op("root", "", "").Root.Path; root != "/" {
				t.Fatalf("root = %q", root)
			}
			op("mkdir", "uploads", "")
			if got := string(op("read", "seed.txt", "").File.Data); got != "seed" {
				t.Fatalf("preview = %q", got)
			}
			source := t.TempDir()
			if err := os.Mkdir(filepath.Join(source, "docs"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(source, "docs", "item.txt"), []byte("fixture"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(source, "empty"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			transfer := func(direction, name, local string) {
				t.Helper()
				if err := files.StartTransfer(ipc.RemoteTool{Directory: "/", Direction: direction, Path: []byte(name), LocalPath: local, Conflict: "ask"}); err != nil {
					t.Fatal(err)
				}
				waitFTPJob(t, files, "complete")
				files.ClearCompletedTransfers()
			}
			transfer("upload", "payload", source)
			op("rename", "payload", "renamed")
			target := filepath.Join(t.TempDir(), "result")
			transfer("download", "renamed", target)
			if data, err := os.ReadFile(filepath.Join(target, "docs", "item.txt")); err != nil || string(data) != "fixture" {
				t.Fatalf("recursive content = %q, %v", data, err)
			}
			if info, err := os.Stat(filepath.Join(target, "empty")); err != nil || info.Size() != 0 {
				t.Fatalf("empty upload = %v, %v", info, err)
			}
			conflict := ipc.RemoteTool{Directory: "/", Direction: "download", Path: []byte("renamed"), LocalPath: target, Conflict: "ask"}
			if err := files.StartTransfer(conflict); err != nil {
				t.Fatal(err)
			}
			job := waitFTPJob(t, files, "conflict")
			if err := files.RetryTransfer(job.ID, "overwrite"); err != nil {
				t.Fatal(err)
			}
			waitFTPJob(t, files, "complete")
			files.ClearCompletedTransfers()
			op("delete", "renamed", "")
			if entries := op("list", "", "").Directory.Entries; len(entries) != 2 {
				t.Fatalf("directory after delete = %+v", entries)
			}

			server.mu.Lock()
			server.dropNext = true
			dataHits, encryptedHits := server.dataHits, server.encryptedDataHits
			server.mu.Unlock()
			if dataHits < 5 || protocol == model.FTPS && encryptedHits != dataHits {
				t.Fatalf("passive data sockets = %d, TLS protected = %d", dataHits, encryptedHits)
			}
			if err := files.StartTransfer(ipc.RemoteTool{Directory: "/", Direction: "download", Path: []byte("seed.txt"), LocalPath: filepath.Join(t.TempDir(), "retry.txt")}); err != nil {
				t.Fatal(err)
			}
			failed := waitFTPJob(t, files, "failed")
			if err := files.RetryTransfer(failed.ID, "ask"); err != nil {
				t.Fatal(err)
			}
			waitFTPJob(t, files, "complete")
			if protocol == model.FTPS {
				config.TLSServerName = "invalid.example"
				if _, err := openFTP(t.Context(), config, "fixture-password", nil, clientTLS); err == nil {
					t.Fatal("accepted certificate for another TLS server name")
				}
			}
		})
	}
}

func waitFTPJob(t *testing.T, files *FileService, state string) ipc.FileTransfer {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		jobs := files.Transfers()
		if len(jobs) == 1 {
			if jobs[0].State == state {
				return jobs[0]
			}
			if jobs[0].State == "failed" || jobs[0].State == "conflict" {
				t.Fatalf("job %+v, want %s", jobs[0], state)
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("jobs %+v, want %s", files.Transfers(), state)
	return ipc.FileTransfer{}
}

func TestFTPPassiveDataThroughSSH(t *testing.T) {
	server := newFakeFTPServer(t, "ftp-user", "fixture-password", false)
	server.mu.Lock()
	server.pasvOnly = true
	server.mu.Unlock()
	sshAddress, knownHosts, keyFile, targets := ftpBastionFixture(t)
	bastionHost, bastionPortText, _ := net.SplitHostPort(sshAddress)
	bastionPort, _ := strconv.Atoi(bastionPortText)
	host, port := server.addr()
	files := NewFTPFiles(model.FileTransferConfig{Protocol: model.FTP, Host: host, Port: port, User: "ftp-user"}, "fixture-password", &Options{
		KnownHosts: knownHosts,
		Chain:      []model.SSHHost{{ID: "bastion", Name: "Fixture", Host: bastionHost, Port: bastionPort, User: "tester", Auth: "key", IdentityFile: keyFile}},
	})
	defer files.Close()
	result, err := files.RemoteFile("read", ipc.RemoteTool{Directory: "/", Path: []byte("seed.txt")})
	if err != nil || string(result.File.Data) != "seed" {
		t.Fatalf("FTP via bastion: %v, %v", result, err)
	}
	var sawControl, sawPassive bool
	for {
		select {
		case addr := <-targets:
			target, targetPort, err := net.SplitHostPort(addr)
			if err != nil || target != host {
				t.Fatalf("SSH dialed unexpected target %q", addr)
			}
			sawControl = sawControl || targetPort == strconv.Itoa(port)
			sawPassive = sawPassive || targetPort != strconv.Itoa(port)
		default:
			if !sawControl || !sawPassive {
				t.Fatalf("SSH control=%v passive=%v", sawControl, sawPassive)
			}
			return
		}
	}
}

func ftpBastionFixture(t *testing.T) (string, string, string, <-chan string) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := ssh.MarshalPrivateKey(key, "loopback fixture")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "fixture-key")
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(encoded), 0o600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	address := listener.Addr().String()
	known := filepath.Join(dir, "known_hosts")
	line := knownhosts.Line([]string{knownhosts.Normalize(address)}, signer.PublicKey())
	if err := os.WriteFile(known, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, pub ssh.PublicKey) (*ssh.Permissions, error) {
		if !bytes.Equal(pub.Marshal(), signer.PublicKey().Marshal()) {
			return nil, errors.New("unexpected fixture key")
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	targets := make(chan string, 32)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveFTPBastion(conn, config, targets)
		}
	}()
	return address, known, keyFile, targets
}

func serveFTPBastion(conn net.Conn, config *ssh.ServerConfig, targets chan<- string) {
	defer conn.Close()
	server, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	defer server.Close()
	go ssh.DiscardRequests(requests)
	for channel := range channels {
		var args struct {
			Host       string
			Port       uint32
			Source     string
			SourcePort uint32
		}
		if channel.ChannelType() != "direct-tcpip" || ssh.Unmarshal(channel.ExtraData(), &args) != nil || args.Host != "127.0.0.1" {
			channel.Reject(ssh.Prohibited, "fixture only forwards to loopback")
			continue
		}
		address := net.JoinHostPort(args.Host, strconv.FormatUint(uint64(args.Port), 10))
		target, err := net.DialTimeout("tcp", address, time.Second)
		if err != nil {
			channel.Reject(ssh.ConnectionFailed, "fixture target unavailable")
			continue
		}
		direct, control, err := channel.Accept()
		if err != nil {
			target.Close()
			continue
		}
		targets <- address
		go ssh.DiscardRequests(control)
		go func() {
			defer target.Close()
			defer direct.Close()
			done := make(chan struct{})
			go func() {
				_, _ = io.Copy(target, direct)
				_ = target.(*net.TCPConn).CloseWrite()
				close(done)
			}()
			_, _ = io.Copy(direct, target)
			_ = direct.CloseWrite()
			<-done
		}()
	}
}

func TestFTPPermissions(t *testing.T) {
	server := newFakeFTPServer(t, "ftp-user", "fixture-password", true)
	host, port := server.addr()
	config := model.FileTransferConfig{Protocol: model.FTPS, Host: host, Port: port, User: "ftp-user", TLSServerName: "localhost"}
	files, err := openFTP(t.Context(), config, "fixture-password", nil, &tls.Config{RootCAs: server.roots})
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	mode, err := files.Permission("/seed.txt")
	if err != nil || mode != 0o644 {
		t.Fatalf("FTP permissions = %04o, %v", mode, err)
	}
	if err := files.Chmod("/seed.txt", 0o600); err != nil {
		t.Fatal(err)
	}
	mode, err = files.Permission("/seed.txt")
	if err != nil || mode != 0o600 {
		t.Fatalf("FTP permissions after chmod = %04o, %v", mode, err)
	}
}
