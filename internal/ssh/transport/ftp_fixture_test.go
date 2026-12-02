package transport

// The loopback FTP server adapts MinCode OSS backend/sftp/ftp_test.go (AGPL-3.0).

import (
	"bufio"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"path"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeFTPServer struct {
	listener net.Listener
	user     string
	password string
	tls      *tls.Config
	roots    *x509.CertPool

	mu                sync.Mutex
	files             map[string][]byte
	dirs              map[string]bool
	modes             map[string]uint64
	dataHits          int
	controlHits       int
	encryptedDataHits int
	dropNext          bool
	pasvOnly          bool
}

func newFakeFTPServer(t *testing.T, user, password string, explicitTLS bool) *fakeFTPServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &fakeFTPServer{
		listener: listener,
		user:     user,
		password: password,
		files:    map[string][]byte{"/seed.txt": []byte("seed")},
		dirs:     map[string]bool{"/": true},
		modes:    map[string]uint64{"/seed.txt": 0o644},
	}
	if explicitTLS {
		server.tls, server.roots = fakeFTPServerTLS(t)
	}
	go server.serve()
	t.Cleanup(func() { _ = listener.Close() })
	return server
}

func fakeFTPServerTLS(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		DNSNames:     []string{"localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(certPEM)
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, roots
}

func (s *fakeFTPServer) addr() (string, int) {
	host, portText, _ := net.SplitHostPort(s.listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	return host, port
}

func (s *fakeFTPServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.controlHits++
		drop := s.dropNext
		s.dropNext = false
		s.mu.Unlock()
		if drop {
			conn.Close()
			continue
		}
		go s.serveControl(conn)
	}
}

func (s *fakeFTPServer) serveControl(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	write := func(format string, values ...any) {
		_, _ = fmt.Fprintf(writer, format+"\r\n", values...)
		_ = writer.Flush()
	}
	write("220 fake ftp")
	var dataListener net.Listener
	defer func() {
		if dataListener != nil {
			dataListener.Close()
		}
	}()
	cwd := "/"
	var renameFrom string
	var restartOffset int
	loggedIn := false
	protected := false
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		command, argument, _ := strings.Cut(line, " ")
		command = strings.ToUpper(command)
		switch command {
		case "AUTH":
			if s.tls == nil {
				write("502 no tls")
				continue
			}
			write("234 tls ready")
			tlsConn := tls.Server(conn, s.tls)
			if tlsConn.Handshake() != nil {
				return
			}
			conn, reader, writer = tlsConn, bufio.NewReader(tlsConn), bufio.NewWriter(tlsConn)
		case "USER":
			if argument != s.user {
				write("530 bad user")
			} else {
				write("331 password")
			}
		case "PASS":
			if argument != s.password {
				write("530 bad password")
			} else {
				loggedIn = true
				write("230 logged in")
			}
		case "FEAT":
			write("211-Features")
			write(" MLST type*;size*;modify*;")
			write(" UTF8")
			write("211 End")
		case "TYPE", "OPTS", "PBSZ":
			write("200 ok")
		case "PROT":
			protected = argument == "P"
			write("200 ok")
		case "PWD":
			write("257 %q", cwd)
		case "CWD":
			dir := argument
			if !path.IsAbs(dir) {
				dir = path.Join(cwd, dir)
			}
			s.mu.Lock()
			exists := s.dirs[dir]
			s.mu.Unlock()
			if !exists {
				write("550 missing directory")
			} else {
				cwd = dir
				write("250 changed")
			}
		case "EPSV", "PASV":
			s.mu.Lock()
			pasvOnly := s.pasvOnly
			s.mu.Unlock()
			if command == "EPSV" && pasvOnly {
				write("502 use PASV")
				continue
			}
			if dataListener != nil {
				_ = dataListener.Close()
			}
			data, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				write("425 unavailable")
				continue
			}
			_ = data.SetDeadline(time.Now().Add(5 * time.Second))
			dataListener = data
			port := data.Addr().(*net.TCPAddr).Port
			if command == "EPSV" {
				write("229 Entering Extended Passive Mode (|||%d|)", port)
			} else {
				write("227 Entering Passive Mode (192,0,2,1,%d,%d)", port/256, port%256)
			}
		case "MLST":
			entry, ok := s.entry(argument)
			if !ok {
				write("550 missing")
			} else {
				write("250-File details")
				write(" %s", entry)
				write("250 End")
			}
		case "SITE":
			mode, name, _ := strings.Cut(strings.TrimPrefix(argument, "CHMOD "), " ")
			number, parseErr := strconv.ParseUint(mode, 8, 9)
			if parseErr != nil || name == "" {
				write("502 unsupported")
				continue
			}
			s.mu.Lock()
			s.modes[name] = number
			s.mu.Unlock()
			write("200 permissions changed")
		case "SIZE":
			s.mu.Lock()
			data, ok := s.files[path.Clean(argument)]
			s.mu.Unlock()
			if !ok {
				write("550 missing")
			} else {
				write("213 %d", len(data))
			}
		case "MLSD", "LIST":
			if !loggedIn || dataListener == nil {
				write("425 unavailable")
				continue
			}
			write("150 opening data")
			dataConn, acceptErr := dataListener.Accept()
			if acceptErr == nil {
				_ = dataConn.SetDeadline(time.Now().Add(5 * time.Second))
				if protected {
					dataConn = tls.Server(dataConn, s.tls)
				}
				s.recordDataHit(protected)
				_, _ = io.WriteString(dataConn, s.list(argument))
				_ = dataConn.Close()
			}
			_ = dataListener.Close()
			dataListener = nil
			write("226 done")
		case "REST":
			restartOffset, _ = strconv.Atoi(argument)
			write("350 restart")
		case "RETR", "STOR":
			if dataListener == nil {
				write("425 unavailable")
				continue
			}
			write("150 opening data")
			dataConn, acceptErr := dataListener.Accept()
			if acceptErr == nil {
				_ = dataConn.SetDeadline(time.Now().Add(5 * time.Second))
				if protected {
					dataConn = tls.Server(dataConn, s.tls)
				}
				s.recordDataHit(protected)
				clean := path.Clean(argument)
				if command == "RETR" {
					s.mu.Lock()
					payload := append([]byte(nil), s.files[clean]...)
					s.mu.Unlock()
					if restartOffset <= len(payload) {
						payload = payload[restartOffset:]
					}
					_, _ = dataConn.Write(payload)
				} else {
					payload, _ := io.ReadAll(dataConn)
					s.mu.Lock()
					if restartOffset > 0 && restartOffset <= len(s.files[clean]) {
						payload = append(append([]byte(nil), s.files[clean][:restartOffset]...), payload...)
					}
					s.files[clean] = payload
					s.mu.Unlock()
				}
				_ = dataConn.Close()
			}
			restartOffset = 0
			_ = dataListener.Close()
			dataListener = nil
			write("226 done")
		case "MKD":
			s.mu.Lock()
			s.dirs[path.Clean(argument)] = true
			s.mu.Unlock()
			write("257 created")
		case "DELE":
			s.mu.Lock()
			delete(s.files, path.Clean(argument))
			s.mu.Unlock()
			write("250 deleted")
		case "RMD":
			s.mu.Lock()
			delete(s.dirs, path.Clean(argument))
			s.mu.Unlock()
			write("250 removed")
		case "RNFR":
			renameFrom = path.Clean(argument)
			write("350 ready")
		case "RNTO":
			s.mu.Lock()
			if data, ok := s.files[renameFrom]; ok {
				delete(s.files, renameFrom)
				s.files[path.Clean(argument)] = data
			}
			if s.dirs[renameFrom] {
				to := path.Clean(argument)
				for item := range s.dirs {
					if item == renameFrom || strings.HasPrefix(item, renameFrom+"/") {
						delete(s.dirs, item)
						s.dirs[to+strings.TrimPrefix(item, renameFrom)] = true
					}
				}
				for item, data := range s.files {
					if strings.HasPrefix(item, renameFrom+"/") {
						delete(s.files, item)
						s.files[to+strings.TrimPrefix(item, renameFrom)] = data
					}
				}
			}
			s.mu.Unlock()
			write("250 renamed")
		case "QUIT":
			write("221 bye")
			return
		default:
			write("502 unsupported")
		}
	}
}

func (s *fakeFTPServer) recordDataHit(protected bool) {
	s.mu.Lock()
	s.dataHits++
	if protected {
		s.encryptedDataHits++
	}
	s.mu.Unlock()
}

func (s *fakeFTPServer) entry(name string) (string, bool) {
	clean := path.Clean(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	if data, ok := s.files[clean]; ok {
		return fmt.Sprintf("type=file;size=%d;modify=20260101000000;UNIX.mode=%04o; %s", len(data), s.modes[clean], path.Base(clean)), true
	}
	if s.dirs[clean] {
		return fmt.Sprintf("type=dir;size=0;modify=20260101000000; %s", path.Base(clean)), true
	}
	return "", false
}

func (s *fakeFTPServer) list(dir string) string {
	cleanDir := path.Clean(dir)
	if cleanDir == "." {
		cleanDir = "/"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var output strings.Builder
	for name, data := range s.files {
		if path.Dir(name) == cleanDir {
			fmt.Fprintf(&output, "type=file;size=%d;modify=20260101000000; %s\r\n", len(data), path.Base(name))
		}
	}
	for name := range s.dirs {
		if name != cleanDir && path.Dir(name) == cleanDir {
			fmt.Fprintf(&output, "type=dir;size=0;modify=20260101000000; %s\r\n", path.Base(name))
		}
	}
	return output.String()
}
