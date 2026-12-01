package ipc

import (
	"bytes"
	"reflect"
	"testing"
)

func TestInspectionNegotiation(t *testing.T) {
	legacy := Hello{Min: 2, Max: 2, Capabilities: ReplayV1 | AttentionV1}
	welcome, err := Negotiate(legacy, LocalHello())
	if err != nil || welcome.Capabilities != legacy.Capabilities {
		t.Fatalf("legacy negotiation = %+v, %v", welcome, err)
	}
	welcome, err = Negotiate(LocalHello(), LocalHello())
	if err != nil || welcome.Capabilities&(FilesV1|GitV1) != FilesV1|GitV1 {
		t.Fatalf("inspection negotiation = %+v, %v", welcome, err)
	}
}

func TestInspectionRequestRoundTrip(t *testing.T) {
	want := Control{Op: "gitDiff", SessionID: "session", Inspect: InspectionRequest{
		Path: []byte{'-', '\n', 0xff}, Diff: StagedDiff,
	}}
	var got Control
	if err := Decode(Marshal(Request, 9, 0, 0, want).Payload, &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded = %+v, %v", got, err)
	}
}

func TestInspectionResponseChunks(t *testing.T) {
	want := Result{Inspect: &InspectionResult{File: &FilePreview{
		Data: bytes.Repeat([]byte{0xff, 7}, 1<<20),
	}}}
	frames, err := InspectionFrames(42, want)
	if err != nil || len(frames) < 2 {
		t.Fatalf("frames = %d, %v", len(frames), err)
	}
	var wire bytes.Buffer
	for _, frame := range frames {
		if err := WriteFrame(&wire, frame); err != nil {
			t.Fatal(err)
		}
	}
	var response InspectionResponse
	var got Result
	for i := range frames {
		frame, err := ReadFrame(&wire, MaxFrame)
		if err != nil {
			t.Fatal(err)
		}
		done, err := response.Accept(frame, &got)
		if err != nil || done != (i == len(frames)-1) {
			t.Fatalf("frame %d: done = %v, error = %v", i, done, err)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("chunked response changed payload")
	}
	response = InspectionResponse{}
	if _, err := response.Accept(frames[1], &got); err == nil {
		t.Fatal("accepted missing chunk")
	}
	response = InspectionResponse{}
	for i := uint64(0); i <= MaxInspection/InspectionChunk; i++ {
		_, err := response.Accept(Frame{Kind: InspectionData, Sequence: i, Payload: bytes.Repeat([]byte{'x'}, InspectionChunk)}, &got)
		if (err != nil) != (i == MaxInspection/InspectionChunk) {
			t.Fatalf("overflow at chunk %d: %v", i, err)
		}
	}
}
