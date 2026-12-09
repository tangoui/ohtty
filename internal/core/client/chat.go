package client

import (
	"context"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

func (c *Client) Chat(ctx context.Context, op string, request ipc.ChatRequest, session string) (ipc.Result, error) {
	if c.Welcome.Capabilities&ipc.ChatV1 == 0 {
		return ipc.Result{}, ipc.ErrVersion
	}
	var result ipc.Result
	err := c.Call(ctx, ipc.Control{Op: op, SessionID: session, TabID: request.TabID, Chat: request}, &result)
	return result, err
}
