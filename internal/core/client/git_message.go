package client

import (
	"context"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func (c *Client) GenerateGitMessage(ctx context.Context, scope ipc.Control, onEvent func(ipc.GitMessageEvent)) error {
	if c.Welcome.Capabilities&ipc.GitWriteV1 == 0 {
		return ipc.ErrProtocol
	}
	scope.Op = "gitMessageStart"
	id := c.next.Add(1)
	var stop func() bool
	cancel := func() {
		c.peer.Send(ipc.Marshal(ipc.Request, c.next.Add(1), id, 0, ipc.Control{Op: "gitMessageCancel"}))
	}
	err := c.callWithCallbacks(ctx, id, scope, nil, nil, func(uint64) error {
		stop = context.AfterFunc(ctx, cancel)
		return nil
	}, onEvent, nil)
	if stop != nil && stop() && ctx.Err() != nil {
		cancel()
	}
	return err
}
