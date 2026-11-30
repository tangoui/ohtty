package ipc

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

type Kind uint8

const (
	Greeting Kind = iota + 1
	GreetingAck
	Request
	Response
	State
	AttachStart
	ReplayChunk
	ReplayEnd
	Output
	GridResize
	StreamEnd
	Input
	Attention
)

const (
	frameHeader = 25
	MaxFrame    = 1 << 20
	MaxReplay   = 24 << 20
	helloFrame  = 4 << 10
)

var (
	ErrFrameSize = errors.New("invalid ohssh frame length")
	ErrVersion   = errors.New("incompatible ohssh protocol version")
	ErrProtocol  = errors.New("invalid ohssh protocol message")
)

type Frame struct {
	Kind                 Kind
	ID, Stream, Sequence uint64
	Payload              []byte
}

func ReadFrame(r io.Reader, limit uint32) (Frame, error) {
	var head [4 + frameHeader]byte
	if _, err := io.ReadFull(r, head[:4]); err != nil {
		return Frame{}, err
	}
	length := binary.BigEndian.Uint32(head[:4])
	if length < frameHeader || length > limit {
		return Frame{}, ErrFrameSize
	}
	if _, err := io.ReadFull(r, head[4:]); err != nil {
		return Frame{}, err
	}
	f := Frame{Kind: Kind(head[4]), ID: binary.BigEndian.Uint64(head[5:13]), Stream: binary.BigEndian.Uint64(head[13:21]), Sequence: binary.BigEndian.Uint64(head[21:29])}
	if length > frameHeader {
		f.Payload = make([]byte, length-frameHeader)
		_, err := io.ReadFull(r, f.Payload)
		return f, err
	}
	return f, nil
}

func WriteFrame(w io.Writer, f Frame) error {
	if len(f.Payload) > MaxFrame-frameHeader {
		return ErrFrameSize
	}
	var header [4 + frameHeader]byte
	binary.BigEndian.PutUint32(header[:4], uint32(len(f.Payload)+frameHeader))
	header[4] = byte(f.Kind)
	binary.BigEndian.PutUint64(header[5:13], f.ID)
	binary.BigEndian.PutUint64(header[13:21], f.Stream)
	binary.BigEndian.PutUint64(header[21:29], f.Sequence)
	if err := writeFull(w, header[:]); err != nil {
		return err
	}
	return writeFull(w, f.Payload)
}

func writeFull(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

type Hello struct {
	Min, Max     uint16
	Capabilities uint64
}

type Welcome struct {
	Version      uint16
	Capabilities uint64
	Instance     string
	Error        string `json:",omitempty"`
}

const ReplayV1 uint64 = 1
const AttentionV1 uint64 = 2

func LocalHello() Hello { return Hello{Min: 1, Max: 1, Capabilities: ReplayV1 | AttentionV1} }

func Negotiate(client, server Hello) (Welcome, error) {
	high := min(client.Max, server.Max)
	if high == 0 || high < max(client.Min, server.Min) {
		return Welcome{}, ErrVersion
	}
	return Welcome{Version: high, Capabilities: client.Capabilities & server.Capabilities}, nil
}

func ServerHandshake(conn net.Conn, instance string) (Welcome, error) {
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	defer conn.SetDeadline(time.Time{})
	f, err := ReadFrame(conn, helloFrame)
	if err != nil {
		return Welcome{}, err
	}
	var hello Hello
	if f.Kind != Greeting || json.Unmarshal(f.Payload, &hello) != nil {
		return Welcome{}, ErrProtocol
	}
	welcome, negotiation := Negotiate(hello, LocalHello())
	welcome.Instance = instance
	if negotiation != nil {
		welcome.Error = negotiation.Error()
	}
	b, _ := json.Marshal(welcome)
	if err := WriteFrame(conn, Frame{Kind: GreetingAck, Payload: b}); err != nil {
		return Welcome{}, err
	}
	return welcome, negotiation
}

func ClientHandshake(conn net.Conn, hello Hello) (Welcome, error) {
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	defer conn.SetDeadline(time.Time{})
	b, _ := json.Marshal(hello)
	if err := WriteFrame(conn, Frame{Kind: Greeting, Payload: b}); err != nil {
		return Welcome{}, err
	}
	f, err := ReadFrame(conn, helloFrame)
	if err != nil {
		return Welcome{}, err
	}
	var welcome Welcome
	if f.Kind != GreetingAck || json.Unmarshal(f.Payload, &welcome) != nil {
		return Welcome{}, ErrProtocol
	}
	if welcome.Error != "" {
		return Welcome{}, fmt.Errorf("%w: %s", ErrVersion, welcome.Error)
	}
	if welcome.Version < hello.Min || welcome.Version > hello.Max || welcome.Capabilities&^hello.Capabilities != 0 {
		return Welcome{}, ErrProtocol
	}
	return welcome, nil
}
