package client

import (
	"context"
	"io"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func (c *Client) GitWrite(ctx context.Context, scope ipc.Control, req ipc.GitWriteRequest, content io.Reader) (ipc.GitWriteResult, error) {
	if c.Welcome.Capabilities&ipc.GitWriteV1 == 0 {
		return ipc.GitWriteResult{Status: ipc.GitWriteReadOnly}, nil
	}
	if req.ContentBytes < 0 || req.ContentBytes > ipc.MaxInspection || (content == nil) != (req.ContentBytes == 0) {
		return ipc.GitWriteResult{}, ipc.ErrFrameSize
	}
	id := c.next.Add(1)
	cancel := func() {
		c.peer.Send(ipc.Marshal(ipc.Request, c.next.Add(1), id, 0, ipc.Control{Op: "gitWriteCancel"}))
	}
	// Only a cancellation after the start frame is queued can apply to it.
	var stop func() bool
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	upload := func(id uint64) error {
		stop = context.AfterFunc(ctx, cancel)
		if content == nil {
			return nil
		}
		var sequence uint64
		remaining := req.ContentBytes
		for remaining > 0 {
			part := make([]byte, min(int64(ipc.InspectionChunk), remaining))
			if _, err := io.ReadFull(content, part); err != nil {
				cancel()
				return err
			}
			if err := c.peer.SendWait(ctx, ipc.Frame{Kind: ipc.GitWriteData, ID: id, Sequence: sequence, Payload: part}); err != nil {
				return err
			}
			remaining -= int64(len(part))
			sequence++
		}
		if _, err := io.ReadFull(content, make([]byte, 1)); err != io.EOF {
			cancel()
			if err == nil {
				err = ipc.ErrFrameSize
			}
			return err
		}
		return c.peer.SendWait(ctx, ipc.Frame{Kind: ipc.GitWriteData, ID: id, Sequence: sequence})
	}
	var result ipc.Result
	scope.Op, scope.GitWrite = "gitWrite", &req
	if err := c.callWithUpload(ctx, id, scope, &result, nil, upload); err != nil {
		if ctx.Err() != nil && stop != nil && stop() {
			cancel()
		}
		return ipc.GitWriteResult{}, err
	}
	if result.GitWrite == nil {
		return ipc.GitWriteResult{}, ipc.ErrProtocol
	}
	return *result.GitWrite, nil
}
