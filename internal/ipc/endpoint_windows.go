package ipc

import (
	"context"
	"net"
	"os"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func Prepare(p Profile) error {
	if err := checkProfileCreation(p); err != nil {
		return err
	}
	return os.MkdirAll(p.Root, 0700)
}

func pipe(p Profile) (string, string, error) {
	token, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", "", err
	}
	sid := token.User.Sid.String()
	brand := "ohtty"
	if p.legacyPipe {
		brand = "ohssh"
	}
	return "\\\\.\\pipe\\" + brand + "-" + sid + "-" + p.Scope, "D:P(A;;GA;;;" + sid + ")", nil
}

func Listen(p Profile) (net.Listener, error) {
	if err := Prepare(p); err != nil {
		return nil, err
	}
	path, acl, err := pipe(p)
	if err != nil {
		return nil, err
	}
	return winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: acl})
}

func Dial(ctx context.Context, p Profile) (net.Conn, error) {
	path, _, err := pipe(p)
	if err != nil {
		return nil, err
	}
	return winio.DialPipeContext(ctx, path)
}
