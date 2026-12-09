package transport

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/textproto"
	"os"
	"strconv"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

// jlaffaye/ftp does not expose SITE commands or the UNIX.mode MLST fact.
type ftpMetadata struct {
	*textproto.Conn
}

func (c *ftpMetadata) command(expected int, format string, args ...any) (int, string, error) {
	id, err := c.Cmd(format, args...)
	if err != nil {
		return 0, "", err
	}
	c.StartResponse(id)
	defer c.EndResponse(id)
	return c.ReadResponse(expected)
}

func openFTPMetadata(ctx context.Context, files *ftpFiles, dial fileDial, address, user, password string, protect bool, tlsConfig *tls.Config) (*ftpMetadata, error) {
	dialCtx, cancel := context.WithTimeout(ctx, ftpDialTimeout)
	defer cancel()
	wire, err := dial(dialCtx, "tcp", address)
	if err != nil {
		return nil, err
	}
	conn, err := files.track(wire)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(dialCtx, func() { conn.Close() })
	defer stop()
	authenticated := false
	defer func() {
		if !authenticated {
			conn.Close()
		}
	}()
	session := &ftpMetadata{textproto.NewConn(conn)}
	if _, _, err := session.ReadResponse(220); err != nil {
		return nil, err
	}
	if protect {
		if _, _, err := session.command(234, "AUTH TLS"); err != nil {
			return nil, err
		}
		secured := tls.Client(conn, tlsConfig)
		if err := secured.HandshakeContext(dialCtx); err != nil {
			return nil, err
		}
		session = &ftpMetadata{textproto.NewConn(secured)}
	}
	code, _, err := session.command(0, "USER %s", user)
	if err != nil {
		return nil, i18n.NewError("backend.ftpLoginFailed")
	}
	if code == 331 {
		code, _, err = session.command(0, "PASS %s", password)
	}
	if code != 230 || err != nil {
		return nil, i18n.NewError("backend.ftpLoginFailed")
	}
	authenticated = true
	return session, nil
}

func (c *ftpFiles) Permission(name string) (uint32, error) {
	if err := checkedFTPPath(name); err != nil {
		return 0, err
	}
	if !c.hasPermissionTarget(name) {
		return 0, i18n.NewError("backend.ftpPermissionViewUnsupported")
	}
	session, err := c.metadata()
	if err != nil {
		return 0, err
	}
	defer session.Close()
	_, _, _ = session.command(200, "OPTS MLST UNIX.mode;")
	_, raw, err := session.command(250, "MLST %s", name)
	if err != nil {
		var reply *textproto.Error
		if errors.As(err, &reply) {
			return 0, i18n.NewError("backend.ftpPermissionsUnavailable")
		}
		return 0, err
	}
	reader := bufio.NewScanner(strings.NewReader(raw))
	for reader.Scan() {
		facts, _, _ := strings.Cut(strings.TrimSpace(reader.Text()), " ")
		for fact := range strings.SplitSeq(facts, ";") {
			key, value, _ := strings.Cut(fact, "=")
			if strings.EqualFold(key, "UNIX.mode") {
				mode, err := strconv.ParseUint(value, 8, 32)
				if err == nil {
					return uint32(mode) & 0o777, nil
				}
			}
		}
	}
	return 0, i18n.NewError("backend.ftpPermissionsUnavailable")
}

func (c *ftpFiles) hasPermissionTarget(name string) bool {
	info, err := c.Lstat(name)
	return err == nil && (info.Mode().IsRegular() || info.IsDir())
}

func (c *ftpFiles) changeMode(name string, mode os.FileMode) error {
	if err := checkedFTPPath(name); err != nil {
		return err
	}
	session, err := c.metadata()
	if err != nil {
		return err
	}
	defer session.Close()
	code, _, err := session.command(0, "SITE CHMOD %03o %s", mode.Perm(), name)
	if err == nil && code >= 200 && code < 300 {
		return nil
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return i18n.NewError("backend.ftpPermissionSetRejected", "code", code)
}
