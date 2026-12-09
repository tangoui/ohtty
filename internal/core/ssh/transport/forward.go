package transport

import (
	"context"
	"net"
	"strconv"

	"github.com/tangoui/ohtty/internal/core/model"
	"golang.org/x/crypto/ssh"
)

func listenForward(client *ssh.Client, rule model.SSHForward) (net.Listener, error) {
	address := rule.BindHost
	if address == "" {
		address = "127.0.0.1"
	}
	bind := net.JoinHostPort(address, strconv.Itoa(rule.BindPort))
	if rule.Kind == "R" {
		return client.Listen("tcp", bind)
	}
	return net.Listen("tcp", bind)
}

func runForward(ctx context.Context, client *ssh.Client, listener net.Listener, rule model.SSHForward) {
	defer listener.Close()
	target := net.JoinHostPort(rule.TargetHost, strconv.Itoa(rule.TargetPort))
	for {
		incoming, err := listener.Accept()
		if err != nil {
			return
		}
		go func() {
			defer incoming.Close()
			if rule.Kind == "D" {
				serveSOCKS5Connection(client, incoming, ctx.Done())
				return
			}
			var outbound net.Conn
			var err error
			if rule.Kind == "R" {
				outbound, err = (&net.Dialer{}).DialContext(ctx, "tcp", target)
			} else {
				outbound, err = client.DialContext(ctx, "tcp", target)
			}
			if err == nil {
				relayConnectionsUntilStopped(incoming, outbound, ctx.Done())
			}
		}()
	}
}
