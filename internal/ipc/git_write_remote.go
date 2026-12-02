package ipc

import (
	"context"
	"errors"
	"io"
)

const GitRemoteBackupMax = 3 << 20

var ErrGitHelperUnavailable = errors.New("remote Git write helper is unavailable")

type GitUndoPreparation struct {
	Path             []byte
	Size             int64
	Mode             uint32
	Exists           bool
	Token, TrashPath string
	Digest, Identity string
	Modified         int64
}

type GitUndoPostimage struct {
	Path                        []byte
	Exists                      bool
	Mode                        uint32
	Digest, Identity, TrashPath string
	Modified                    int64
}

type GitUndoRestoreRequest struct {
	Path          []byte
	Before, After GitUndoPostimage
	Pending       bool
}

type GitWritePrepare func(GitUndoPreparation, io.Reader) error

func GitHelperHandshake(input io.Reader, output io.Writer) (uint64, error) {
	if err := WriteFrame(output, Marshal(Greeting, 0, 0, 0, LocalHello())); err != nil {
		return 0, err
	}
	frame, err := ReadFrame(input, helloFrame)
	if err != nil {
		return 0, err
	}
	var welcome Welcome
	if frame.Kind != GreetingAck || Decode(frame.Payload, &welcome) != nil ||
		welcome.Version != 2 || welcome.Error != "" || welcome.Capabilities&^LocalHello().Capabilities != 0 {
		return 0, ErrProtocol
	}
	return welcome.Capabilities, nil
}

func GitHelperWelcome(input io.Reader, output io.Writer) (uint64, error) {
	frame, err := ReadFrame(input, helloFrame)
	if err != nil {
		return 0, err
	}
	var hello Hello
	if frame.Kind != Greeting || Decode(frame.Payload, &hello) != nil {
		return 0, ErrProtocol
	}
	welcome, err := Negotiate(hello, LocalHello())
	if err != nil {
		return 0, err
	}
	return welcome.Capabilities, WriteFrame(output, Marshal(GreetingAck, 0, 0, 0, welcome))
}

func WriteGitRemoteBody(send func(Frame) error, id uint64, size int64, content io.Reader) error {
	if size == 0 {
		return nil
	}
	if size < 0 || size > MaxInspection || content == nil {
		return ErrFrameSize
	}
	var sequence uint64
	for size > 0 {
		part := make([]byte, min(int64(InspectionChunk), size))
		if _, err := io.ReadFull(content, part); err != nil {
			return err
		}
		if err := send(Frame{Kind: GitWriteData, ID: id, Sequence: sequence, Payload: part}); err != nil {
			return err
		}
		sequence++
		size -= int64(len(part))
	}
	return send(Frame{Kind: GitWriteData, ID: id, Sequence: sequence})
}

func readGitRemoteBody(read func() (Frame, error), id uint64, size int64) (*GitWriteBody, error) {
	body, err := NewGitWriteBody("", size)
	if err != nil {
		return nil, err
	}
	for {
		frame, err := read()
		if err == nil && frame.ID != id {
			err = ErrProtocol
		}
		if err != nil {
			body.Close()
			return nil, err
		}
		done, err := body.Accept(frame)
		if err != nil {
			body.Close()
			return nil, err
		}
		if done {
			return body, nil
		}
	}
}

func CallRemoteGitWrite(input io.Reader, output io.Writer, first Frame, directory string, req GitWriteRequest, content io.Reader, prepare GitWritePrepare) (GitWriteResult, error) {
	if first.Kind == 0 {
		first = Marshal(Request, 1, 0, 0, Control{Op: "sshTool", Name: "gitWrite", RemoteTool: RemoteTool{Directory: directory, GitWrite: &req}})
	}
	send := func(f Frame) error { return WriteFrame(output, f) }
	read := func() (Frame, error) { return ReadFrame(input, MaxFrame) }
	if req.ContentBytes < 0 || req.ContentBytes > MaxInspection || (req.ContentBytes > 0 && content == nil) {
		return GitWriteResult{}, ErrFrameSize
	}
	if err := send(first); err != nil {
		return GitWriteResult{}, err
	}
	if err := WriteGitRemoteBody(send, first.ID, req.ContentBytes, content); err != nil {
		return GitWriteResult{}, err
	}
	accepted := false
	var response InspectionResponse
	for {
		frame, err := read()
		if err != nil {
			if accepted {
				return GitWriteResult{Status: GitWriteIndeterminate, Code: "remote-reply-lost"}, nil
			}
			return GitWriteResult{}, err
		}
		if frame.ID != first.ID || frame.Stream != 0 {
			return GitWriteResult{}, ErrProtocol
		}
		switch frame.Kind {
		case GitWriteAccepted:
			if accepted || len(frame.Payload) != 0 {
				return GitWriteResult{}, ErrProtocol
			}
			accepted = true
		case GitWritePrepareData:
			var meta GitUndoPreparation
			if !accepted || Decode(frame.Payload, &meta) != nil || meta.Size < 0 || meta.Size > GitRemoteBackupMax {
				return GitWriteResult{}, ErrProtocol
			}
			var data io.Reader
			var body *GitWriteBody
			if meta.Size > 0 {
				body, err = readGitRemoteBody(read, first.ID, meta.Size)
				if err != nil {
					return GitWriteResult{}, err
				}
				data = body
			}
			if prepare == nil {
				err = ErrProtocol
			} else {
				err = prepare(meta, data)
			}
			if body != nil {
				body.Close()
			}
			if err != nil {
				// Closing the connection cancels the server while it waits for
				// acknowledgment. No mutation has been authorized for this file.
				return GitWriteResult{}, err
			}
			if err := send(Frame{Kind: GitWriteAck, ID: first.ID, Sequence: frame.Sequence}); err != nil {
				return GitWriteResult{Status: GitWriteIndeterminate, Code: "remote-reply-lost"}, nil
			}
		case InspectionData, Response:
			var result Result
			done, err := response.Accept(frame, &result)
			if err != nil {
				if accepted {
					return GitWriteResult{Status: GitWriteIndeterminate, Code: "remote-reply-lost"}, nil
				}
				return GitWriteResult{}, err
			}
			if done {
				if result.Error != "" {
					return GitWriteResult{}, errors.New(result.Error)
				}
				if result.GitWrite == nil {
					return GitWriteResult{}, ErrProtocol
				}
				return *result.GitWrite, nil
			}
		default:
			return GitWriteResult{}, ErrProtocol
		}
	}
}

// ServeRemoteGitWrite consumes one request after authentication. A single
// concurrent reader handles backup acknowledgments and peer cancellation.
func ServeRemoteGitWrite(ctx context.Context, first Frame, read func() (Frame, error), send func(Frame) error, run func(context.Context, RemoteTool, io.Reader, GitWritePrepare) GitWriteResult) error {
	var control Control
	if first.Kind != Request || first.ID == 0 || first.Stream != 0 || first.Sequence != 0 ||
		Decode(first.Payload, &control) != nil || control.Op != "sshTool" || control.Name != "gitWrite" || control.RemoteTool.GitWrite == nil {
		return ErrProtocol
	}
	tool := control.RemoteTool
	size := tool.GitWrite.ContentBytes
	if size < 0 || size > MaxInspection {
		return ErrFrameSize
	}
	var content io.Reader
	if size > 0 {
		body, err := readGitRemoteBody(read, first.ID, size)
		if err != nil {
			return err
		}
		defer body.Close()
		content = body
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ack := make(chan Frame, 1)
	go func() {
		for {
			f, err := read()
			if err != nil || f.Kind != GitWriteAck || f.ID != first.ID || f.Stream != 0 || len(f.Payload) != 0 {
				cancel()
				return
			}
			select {
			case ack <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	if err := send(Frame{Kind: GitWriteAccepted, ID: first.ID}); err != nil {
		return err
	}
	var sequence uint64
	prepare := func(meta GitUndoPreparation, data io.Reader) error {
		sequence++
		if err := send(Marshal(GitWritePrepareData, first.ID, 0, sequence, meta)); err != nil {
			return err
		}
		if err := WriteGitRemoteBody(send, first.ID, meta.Size, data); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case f := <-ack:
			if f.Sequence != sequence {
				return ErrProtocol
			}
			return nil
		}
	}
	result := run(ctx, tool, content, prepare)
	frames, err := InspectionFrames(first.ID, Result{GitWrite: &result})
	if err != nil {
		return err
	}
	for _, frame := range frames {
		if err := send(frame); err != nil {
			return err
		}
	}
	return nil
}
