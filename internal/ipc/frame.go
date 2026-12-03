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
	InspectionData
	GitUpdates
	GitDiscoveryProgress
	AgentInventoryChanged
	GitWriteData
	GitWriteAccepted
	GitWritePrepareData
	GitWriteAck
	GitMessageData
	AIRequest
	AIResponse
	AIResourceUpdate
	FileSearchProgress
	FileSaveRequest
)

const (
	frameHeader = 25
	MaxFrame    = 1 << 20
	MaxReplay   = 24 << 20
	helloFrame  = 4 << 10
)

var (
	ErrFrameSize = errors.New("invalid ohtty frame length")
	ErrVersion   = errors.New("incompatible ohtty protocol version")
	ErrProtocol  = errors.New("invalid ohtty protocol message")
)

type Frame struct {
	Kind                 Kind
	ID, Stream, Sequence uint64
	Payload              []byte
}

func ReadFrame(r io.Reader, limit uint32) (Frame, error) {
	return readFrame(r, limit, limit)
}

func readFileSaveFrame(r io.Reader) (Frame, error) {
	return readFrame(r, MaxFrame, MaxInspection)
}

func readFrame(r io.Reader, limit, saveLimit uint32) (Frame, error) {
	var head [4 + frameHeader]byte
	if _, err := io.ReadFull(r, head[:4]); err != nil {
		return Frame{}, err
	}
	length := binary.BigEndian.Uint32(head[:4])
	if length < frameHeader || length > saveLimit {
		return Frame{}, ErrFrameSize
	}
	if _, err := io.ReadFull(r, head[4:]); err != nil {
		return Frame{}, err
	}
	f := Frame{Kind: Kind(head[4]), ID: binary.BigEndian.Uint64(head[5:13]), Stream: binary.BigEndian.Uint64(head[13:21]), Sequence: binary.BigEndian.Uint64(head[21:29])}
	if length > limit && f.Kind != FileSaveRequest {
		return Frame{}, ErrFrameSize
	}
	if length > frameHeader {
		f.Payload = make([]byte, length-frameHeader)
		_, err := io.ReadFull(r, f.Payload)
		return f, err
	}
	return f, nil
}

func WriteFrame(w io.Writer, f Frame) error {
	limit := MaxFrame
	if f.Kind == FileSaveRequest {
		limit = MaxInspection
	}
	if len(f.Payload) > limit-frameHeader {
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
	AI           *AIHint `json:",omitempty"`
}

type Welcome struct {
	Version      uint16
	Capabilities uint64
	Instance     string
	Error        string  `json:",omitempty"`
	AI           *AIHint `json:"-"`
}

const ReplayV1 uint64 = 1
const AttentionV1 uint64 = 2
const FilesV1 uint64 = 4
const GitV1 uint64 = 8
const SessionTabsV1 uint64 = 16
const GroupsV1 uint64 = 32
const FileActionsV1 uint64 = 64
const FileWritesV1 uint64 = 128
const FileSearchV1 uint64 = 256
const TypedTabsV1 uint64 = 512
const TerminalDisplayV1 uint64 = 1024
const TerminalSSHV1 uint64 = 2048
const GitDiscoveryV1 uint64 = 8192
const RemoteToolsV1 uint64 = 16384
const GitPolishV1 uint64 = 1 << 15
const SFTPPolishV1 uint64 = 1 << 16
const AgentToolsV1 uint64 = 1 << 20
const ChatV1 uint64 = 1 << 21
const ChatComposerV1 uint64 = 1 << 22
const RemoteFileChangesV1 uint64 = 1 << 23
const AgentInventoryV1 uint64 = 1 << 24
const AIControlV1 uint64 = 1 << 27

const WorkspaceSearchV1 uint64 = 1 << 30
const FileDocumentV1 uint64 = 1 << 31
const FilesWorkbenchV1 uint64 = 1 << 32
const FilesWorkbenchTabsV1 uint64 = 1 << 33
const FilesWorkbenchAIV1 uint64 = 1 << 34

func LocalHello() Hello {
	return Hello{Min: 2, Max: 2, Capabilities: ReplayV1 | AttentionV1 | FilesV1 | GitV1 | SessionTabsV1 | GroupsV1 | FileActionsV1 | FileWritesV1 | FileSearchV1 | TypedTabsV1 | TerminalDisplayV1 | TerminalSSHV1 | GitDiscoveryV1 | RemoteToolsV1 | GitPolishV1 | SFTPPolishV1 | AgentToolsV1 | ChatV1 | ChatComposerV1 | RemoteFileChangesV1 | AgentInventoryV1 | GitWriteV1 | SSHGitWriteV1 | AIControlV1 | WorkspaceSearchV1 | FileDocumentV1 | FilesWorkbenchV1 | FilesWorkbenchTabsV1 | FilesWorkbenchAIV1}
}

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
	if hello.AI != nil {
		welcome.AI = hello.AI
		welcome.Capabilities &= AIControlV1
	}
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
