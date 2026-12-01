package transport

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestForwardRelayDrainsResponseAfterRequestEOF(t *testing.T) {
	openPair := func() (*net.TCPConn, *net.TCPConn) {
		t.Helper()
		listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		peer, err := net.DialTCP("tcp", nil, listener.Addr().(*net.TCPAddr))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { peer.Close() })
		relay, err := listener.AcceptTCP()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { relay.Close() })
		deadline := time.Now().Add(3 * time.Second)
		for _, conn := range []*net.TCPConn{peer, relay} {
			if err := conn.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
		}
		return peer, relay
	}
	requester, incoming := openPair()
	service, outbound := openPair()
	stop := make(chan struct{})
	defer close(stop)
	finished := make(chan struct{})
	go func() {
		relayConnectionsUntilStopped(incoming, outbound, stop)
		close(finished)
	}()
	if _, err := io.WriteString(requester, "request"); err != nil {
		t.Fatal(err)
	}
	if err := requester.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if body, err := io.ReadAll(service); err != nil || string(body) != "request" {
		t.Fatalf("service read %q, %v", body, err)
	}
	if _, err := io.WriteString(service, "response after EOF"); err != nil {
		t.Fatal(err)
	}
	if err := service.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if body, err := io.ReadAll(requester); err != nil || string(body) != "response after EOF" {
		t.Fatalf("requester read %q, %v", body, err)
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("relay remained open after both directions reached EOF")
	}
}
