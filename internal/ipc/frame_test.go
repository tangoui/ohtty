package ipc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"reflect"
	"testing"
)

func TestFrameRoundTripAndLimits(t *testing.T) {
	frame := Frame{Kind: Output, Stream: 71, Sequence: 123, Payload: []byte{0, 255, 27, 13}}
	var wire bytes.Buffer
	if err := WriteFrame(&wire, frame); err != nil {
		t.Fatal(err)
	}
	result, err := ReadFrame(&wire, MaxFrame)
	if err != nil || !reflect.DeepEqual(frame, result) {
		t.Fatalf("%+v %v", result, err)
	}
	var large [4]byte
	binary.BigEndian.PutUint32(large[:], MaxFrame+1)
	if _, err := ReadFrame(bytes.NewReader(large[:]), MaxFrame); !errors.Is(err, ErrFrameSize) {
		t.Fatal(err)
	}
	if _, err := ReadFrame(bytes.NewReader(large[:2]), MaxFrame); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}

func TestNegotiateVersionAndReplay(t *testing.T) {
	welcome, err := Negotiate(Hello{Min: 1, Max: 3, Capabilities: ReplayV1 | 8}, Hello{Min: 1, Max: 2, Capabilities: ReplayV1})
	if err != nil || welcome.Version != 2 || welcome.Capabilities != ReplayV1 {
		t.Fatalf("%+v %v", welcome, err)
	}
	welcome, err = Negotiate(Hello{Min: 1, Max: 1}, LocalHello())
	if !errors.Is(err, ErrVersion) {
		t.Fatalf("%+v %v", welcome, err)
	}
	if _, err := Negotiate(Hello{Min: 3, Max: 4}, LocalHello()); !errors.Is(err, ErrVersion) {
		t.Fatal(err)
	}
}

func TestSlowStreamAndCancellation(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	peer := NewPeer(left)
	defer peer.Close()
	for i := 0; i < 9; i++ {
		if !peer.Send(Frame{Kind: Output, Payload: make([]byte, MaxFrame/2)}) {
			break
		}
		if i == 8 {
			t.Fatal("slow stream was not cut off")
		}
	}
	if _, err := peer.Read(); err == nil {
		t.Fatal("closed peer kept reading")
	}
}

func TestLargeFileSaveFrameRequiresNegotiatedReader(t *testing.T) {
	request := Frame{Kind: FileSaveRequest, ID: 1, Payload: bytes.Repeat([]byte{'x'}, MaxFrame+1)}
	var wire bytes.Buffer
	if err := WriteFrame(&wire, request); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFrame(bytes.NewReader(wire.Bytes()), MaxFrame); !errors.Is(err, ErrFrameSize) {
		t.Fatalf("ordinary reader accepted large save: %v", err)
	}
	result, err := readFileSaveFrame(bytes.NewReader(wire.Bytes()))
	if err != nil || result.Kind != request.Kind || !bytes.Equal(result.Payload, request.Payload) {
		t.Fatalf("document reader could not round trip save: %v", err)
	}
	wire.Bytes()[4] = byte(Request)
	if _, err := readFileSaveFrame(bytes.NewReader(wire.Bytes())); !errors.Is(err, ErrFrameSize) {
		t.Fatalf("document reader accepted ordinary oversized frame: %v", err)
	}
}

func TestFileWorkspaceProtocolAlongsideAIAndGit(t *testing.T) {
	capabilities := []uint64{GitWriteV1, SSHGitWriteV1, AIControlV1, WorkspaceSearchV1, FileDocumentV1}
	var expected uint64
	for _, capability := range capabilities {
		if capability == 0 || capability&(capability-1) != 0 || expected&capability != 0 {
			t.Fatalf("invalid or duplicate capability bit %#x", capability)
		}
		expected |= capability
	}
	hello := LocalHello()
	welcome, err := Negotiate(hello, hello)
	if err != nil || welcome.Capabilities&expected != expected {
		t.Fatalf("mixed capability negotiation = %#x: %v", welcome.Capabilities, err)
	}
	for offset, frame := range []Kind{
		GitWriteData, GitWriteAccepted, GitWritePrepareData, GitWriteAck, GitMessageData,
		AIRequest, AIResponse, AIResourceUpdate, FileSearchProgress, FileSaveRequest,
	} {
		if want := Kind(18 + offset); frame != want {
			t.Errorf("frame at offset %d = %d, want %d", offset, frame, want)
		}
	}
}
