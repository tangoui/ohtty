// Derived from MinCode OSS backend/terminal/port_forward.go, AGPL-3.0.
package transport

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

const socksHandshakeTimeout = 8 * time.Second

type sshDialer interface {
	Dial(string, string) (net.Conn, error)
}

func serveSOCKS5Connection(client sshDialer, in net.Conn, stop <-chan struct{}) {
	defer in.Close()
	_ = in.SetDeadline(time.Now().Add(socksHandshakeTimeout))

	header := make([]byte, 2)
	if _, err := io.ReadFull(in, header); err != nil || header[0] != 5 || header[1] == 0 {
		return
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(in, methods); err != nil {
		return
	}
	if !containsByte(methods, 0) {
		_, _ = in.Write([]byte{5, 0xff})
		return
	}
	if _, err := in.Write([]byte{5, 0}); err != nil {
		return
	}

	request := make([]byte, 4)
	if _, err := io.ReadFull(in, request); err != nil || request[0] != 5 {
		return
	}
	if request[1] != 1 {
		writeSOCKS5Reply(in, 7, nil)
		return
	}
	host, err := readSOCKS5Host(in, request[3])
	if err != nil {
		writeSOCKS5Reply(in, 8, nil)
		return
	}
	portBytes := make([]byte, 2)
	if _, err = io.ReadFull(in, portBytes); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(portBytes)
	if port == 0 {
		writeSOCKS5Reply(in, 4, nil)
		return
	}

	out, err := client.Dial("tcp", net.JoinHostPort(host, fmt.Sprint(port)))
	if err != nil {
		writeSOCKS5Reply(in, 5, nil)
		return
	}
	if err = writeSOCKS5Reply(in, 0, out.LocalAddr()); err != nil {
		_ = out.Close()
		return
	}
	_ = in.SetDeadline(time.Time{})
	relayConnectionsUntilStopped(in, out, stop)
}

func containsByte(values []byte, target byte) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func readSOCKS5Host(r io.Reader, atyp byte) (string, error) {
	switch atyp {
	case 1:
		address := make([]byte, net.IPv4len)
		if _, err := io.ReadFull(r, address); err != nil {
			return "", err
		}
		return net.IP(address).String(), nil
	case 3:
		length := []byte{0}
		if _, err := io.ReadFull(r, length); err != nil || length[0] == 0 {
			return "", errors.New("invalid SOCKS domain")
		}
		address := make([]byte, int(length[0]))
		if _, err := io.ReadFull(r, address); err != nil {
			return "", err
		}
		return string(address), nil
	case 4:
		address := make([]byte, net.IPv6len)
		if _, err := io.ReadFull(r, address); err != nil {
			return "", err
		}
		return net.IP(address).String(), nil
	default:
		return "", errors.New("unsupported SOCKS address type")
	}
}

func writeSOCKS5Reply(w io.Writer, reply byte, address net.Addr) error {
	ip := net.IPv4zero
	port := uint16(0)
	if tcpAddress, ok := address.(*net.TCPAddr); ok {
		if tcpAddress.IP != nil {
			ip = tcpAddress.IP
		}
		if tcpAddress.Port > 0 && tcpAddress.Port <= 65535 {
			port = uint16(tcpAddress.Port)
		}
	}
	response := []byte{5, reply, 0}
	if ipv4 := ip.To4(); ipv4 != nil {
		response = append(response, 1)
		response = append(response, ipv4...)
	} else {
		response = append(response, 4)
		response = append(response, ip.To16()...)
	}
	response = binary.BigEndian.AppendUint16(response, port)
	_, err := w.Write(response)
	return err
}

func relayConnectionsUntilStopped(a, b net.Conn, stop <-chan struct{}) {
	defer a.Close()
	defer b.Close()
	done := make(chan bool, 2)
	copyDirection := func(dst, src net.Conn) {
		_, err := io.Copy(dst, src)
		if err == nil {
			// TCP and SSH connections can deliver EOF without closing the
			// direction that may still be carrying a response.
			if writer, ok := dst.(interface{ CloseWrite() error }); ok {
				done <- writer.CloseWrite() == nil
				return
			}
		}
		done <- false
	}
	go copyDirection(a, b)
	go copyDirection(b, a)
	for range 2 {
		select {
		case <-stop:
			return
		case drained := <-done:
			if !drained {
				return
			}
		}
	}
}
