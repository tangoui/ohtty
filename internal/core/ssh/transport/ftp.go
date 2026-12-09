package transport

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
)

const ftpDialTimeout = 8 * time.Second

type fileDial func(context.Context, string, string) (net.Conn, error)

func NewFTPFiles(config model.FileTransferConfig, password string, bastion *Options) *FileService {
	ctx, cancel := context.WithCancel(context.Background())
	return &FileService{ctx: ctx, cancel: cancel, tools: newRemoteTools(), open: func(ctx context.Context) (fileClient, error) {
		if bastion == nil {
			return openFTP(ctx, config, password, nil, nil)
		}
		connectCtx, cancel := context.WithTimeout(ctx, ftpDialTimeout)
		defer cancel()
		conn, err := (&Process{probe: true}).connect(connectCtx, *bastion)
		if err != nil {
			return nil, err
		}
		client, err := openFTP(ctx, config, password, conn.target.DialContext, nil)
		if err != nil {
			conn.Close()
			return nil, err
		}
		client.tunnelClose = conn.Close
		return client, nil
	}}
}

// FTPFiles reuses the live SSH connection, including after the terminal reconnects.
func (p *Process) FTPFiles(config model.FileTransferConfig, password string) *FileService {
	ctx, cancel := context.WithCancel(p.ctx)
	return &FileService{ctx: ctx, cancel: cancel, tools: newRemoteTools(), open: func(ctx context.Context) (fileClient, error) {
		conn, err := p.currentClient()
		if err != nil {
			return nil, err
		}
		return openFTP(ctx, config, password, conn.DialContext, nil)
	}}
}

type ftpFiles struct {
	server      *ftp.ServerConn
	mu          sync.Mutex
	connections map[*ftpTrackedConn]struct{}
	closed      bool
	stop        func() bool
	tunnelClose func()
	metadata    func() (*ftpMetadata, error)
}

type ftpDialConn struct {
	net.Conn
	address *net.TCPAddr
}

func (c ftpDialConn) RemoteAddr() net.Addr { return c.address }

func openFTP(ctx context.Context, config model.FileTransferConfig, password string, dial fileDial, tlsConfig *tls.Config) (*ftpFiles, error) {
	if strings.ContainsAny(config.User+password, "\r\n\x00") {
		return nil, i18n.NewError("backend.ftpCredentialsInvalid")
	}
	if dial == nil {
		dial = (&net.Dialer{Timeout: ftpDialTimeout}).DialContext
	}
	if tlsConfig == nil {
		tlsConfig = &tls.Config{}
	} else {
		tlsConfig = tlsConfig.Clone()
	}
	tlsConfig.MinVersion = max(tlsConfig.MinVersion, tls.VersionTLS12)
	tlsConfig.ServerName = config.TLSServerName
	if tlsConfig.ServerName == "" {
		tlsConfig.ServerName = config.Host
	}
	files := &ftpFiles{connections: make(map[*ftpTrackedConn]struct{})}
	files.stop = context.AfterFunc(ctx, files.closeConnections)
	port := strconv.Itoa(config.Port)
	control := true
	protect := config.Protocol == model.FTPS
	// The MinCode OSS FTP adapter uses the same dialer for both sockets.
	// Use the configured host even if a PASV reply advertises another address.
	dialFTP := func(network, address string) (net.Conn, error) {
		_, requestedPort, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		isControl := control
		control = false
		dialCtx, cancel := context.WithTimeout(ctx, ftpDialTimeout)
		defer cancel()
		conn, err := dial(dialCtx, network, net.JoinHostPort(config.Host, requestedPort))
		if err != nil {
			return nil, err
		}
		tracked, err := files.track(conn)
		if err != nil {
			return nil, err
		}
		if isControl {
			// The FTP library expects a TCPAddr even for SSH direct-tcpip.
			return ftpDialConn{Conn: tracked, address: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: config.Port}}, nil
		}
		if protect {
			// The library starts the data handshake after RETR/STOR/MLSD.
			return tls.Client(tracked, tlsConfig), nil
		}
		return tracked, nil
	}
	options := []ftp.DialOption{ftp.DialWithDialFunc(dialFTP), ftp.DialWithTrustPasvIP(false)}
	if protect {
		options = append(options, ftp.DialWithExplicitTLS(tlsConfig))
	}
	setupTimeout := time.AfterFunc(ftpDialTimeout, files.closeConnections)
	defer setupTimeout.Stop()
	server, err := ftp.Dial(net.JoinHostPort(config.Host, port), options...)
	if err != nil {
		files.Close()
		return nil, i18n.WrapError(err, "backend.ftpConnectFailed", "error", err)
	}
	if err := server.Login(config.User, password); err != nil {
		files.Close()
		// Authentication replies may echo credentials.
		return nil, i18n.NewError("backend.ftpCheckCredentials")
	}
	files.server = server
	files.metadata = func() (*ftpMetadata, error) {
		return openFTPMetadata(ctx, files, dial, net.JoinHostPort(config.Host, port), config.User, password, protect, tlsConfig)
	}
	return files, nil
}

type ftpTrackedConn struct {
	net.Conn
	owner *ftpFiles
}

// SSH channel sockets lack SetDeadline. Close a stalled socket from a timer
// around the read or write so the same timeout also works through a bastion.
func (c *ftpTrackedConn) Read(data []byte) (int, error) {
	timer := time.AfterFunc(30*time.Second, func() { c.Close() })
	defer timer.Stop()
	return c.Conn.Read(data)
}

func (c *ftpTrackedConn) Write(data []byte) (int, error) {
	timer := time.AfterFunc(30*time.Second, func() { c.Close() })
	defer timer.Stop()
	return c.Conn.Write(data)
}

func (c *ftpTrackedConn) Close() error {
	c.owner.mu.Lock()
	delete(c.owner.connections, c)
	c.owner.mu.Unlock()
	return c.Conn.Close()
}

func (c *ftpFiles) track(conn net.Conn) (*ftpTrackedConn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		conn.Close()
		return nil, net.ErrClosed
	}
	tracked := &ftpTrackedConn{Conn: conn, owner: c}
	c.connections[tracked] = struct{}{}
	return tracked, nil
}

func (c *ftpFiles) closeConnections() {
	c.mu.Lock()
	connections := c.connections
	c.connections, c.closed = nil, true
	c.mu.Unlock()
	for conn := range connections {
		conn.Conn.Close()
	}
}

func (c *ftpFiles) Close() error {
	c.stop()
	c.closeConnections()
	c.mu.Lock()
	closeTunnel := c.tunnelClose
	c.tunnelClose = nil
	c.mu.Unlock()
	if closeTunnel != nil {
		closeTunnel()
	}
	return nil
}

func checkedFTPPath(name string) error {
	if strings.ContainsAny(name, "\r\n\x00") {
		return i18n.NewError("backend.ftpPathInvalid")
	}
	return nil
}

func (c *ftpFiles) ResolveDir(name string) (string, error) {
	if err := checkedFTPPath(name); err != nil {
		return "", err
	}
	if name != "." {
		if err := c.server.ChangeDir(name); err != nil {
			return "", err
		}
	}
	resolved, err := c.server.CurrentDir()
	if err != nil {
		return "", err
	}
	if !path.IsAbs(resolved) || checkedFTPPath(resolved) != nil {
		return "", i18n.NewError("backend.ftpDirectoryInvalid")
	}
	return path.Clean(resolved), nil
}

func (c *ftpFiles) RealPath(name string) (string, error) {
	info, err := c.Lstat(name)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", i18n.NewError("backend.ftpSymlinkUnresolved")
	}
	if info.IsDir() {
		return c.ResolveDir(name)
	}
	return name, nil
}

func (c *ftpFiles) ReadDir(name string) ([]os.FileInfo, error) {
	if err := checkedFTPPath(name); err != nil {
		return nil, err
	}
	entries, err := c.server.List(name)
	if err != nil {
		return nil, err
	}
	files := make([]os.FileInfo, 0, len(entries))
	for _, entry := range entries {
		if validRemoteName(entry.Name) && checkedFTPPath(entry.Name) == nil {
			files = append(files, ftpFileInfo{entry})
		}
	}
	return files, nil
}

func (c *ftpFiles) Stat(name string) (os.FileInfo, error) { return c.Lstat(name) }

func (c *ftpFiles) Lstat(name string) (os.FileInfo, error) {
	if name == "/" {
		return ftpFileInfo{&ftp.Entry{Name: "/", Type: ftp.EntryTypeFolder}}, nil
	}
	if err := checkedFTPPath(name); err != nil {
		return nil, err
	}
	// Listing the parent distinguishes a missing item from a denied LIST.
	entries, err := c.ReadDir(path.Dir(name))
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Name() == path.Base(name) {
			return entry, nil
		}
	}
	return nil, &os.PathError{Op: "stat", Path: name, Err: os.ErrNotExist}
}

func (c *ftpFiles) Open(name string) (io.ReadCloser, error) {
	if err := checkedFTPPath(name); err != nil {
		return nil, err
	}
	return c.server.Retr(name)
}

func (c *ftpFiles) Store(name string, contents io.Reader) error {
	if err := checkedFTPPath(name); err != nil {
		return err
	}
	return c.server.Stor(name, contents)
}

func (c *ftpFiles) Mkdir(name string) error {
	if err := checkedFTPPath(name); err != nil {
		return err
	}
	return c.server.MakeDir(name)
}

func (c *ftpFiles) Remove(name string) error {
	if err := checkedFTPPath(name); err != nil {
		return err
	}
	return c.server.Delete(name)
}

func (c *ftpFiles) RemoveDirectory(name string) error {
	if err := checkedFTPPath(name); err != nil {
		return err
	}
	return c.server.RemoveDir(name)
}

func (c *ftpFiles) Rename(from, to string) error {
	if err := checkedFTPPath(from + to); err != nil {
		return err
	}
	return c.server.Rename(from, to)
}

func (c *ftpFiles) PosixRename(from, to string) error { return replaceSFTPDirectory(c, from, to) }
func (c *ftpFiles) Chmod(name string, mode os.FileMode) error {
	return c.changeMode(name, mode)
}
func (c *ftpFiles) CanChmod() bool { return true }

type ftpFileInfo struct{ entry *ftp.Entry }

func (f ftpFileInfo) Name() string       { return f.entry.Name }
func (f ftpFileInfo) Size() int64        { return int64(f.entry.Size) }
func (f ftpFileInfo) ModTime() time.Time { return f.entry.Time }
func (f ftpFileInfo) IsDir() bool        { return f.entry.Type == ftp.EntryTypeFolder }
func (f ftpFileInfo) Sys() any           { return nil }
func (f ftpFileInfo) Mode() os.FileMode {
	switch f.entry.Type {
	case ftp.EntryTypeFile:
		return 0
	case ftp.EntryTypeFolder:
		return os.ModeDir
	case ftp.EntryTypeLink:
		return os.ModeSymlink
	default:
		return os.ModeIrregular
	}
}
