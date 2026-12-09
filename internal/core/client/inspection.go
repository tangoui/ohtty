package client

import "github.com/tangoui/ohtty/internal/core/ipc"

type pendingResult struct {
	gitMessage   func(ipc.GitMessageEvent)
	progress     func(ipc.GitRepositoryEntry)
	fileProgress func([]ipc.FileMatch)
	response     chan ipc.Result
	inspection   bool
	chunks       ipc.InspectionResponse
	done         bool
}

// accept is used only by the client's reader.
func (p *pendingResult) accept(f ipc.Frame) bool {
	if p.done || (!p.inspection && f.Kind != ipc.Response) {
		return false
	}
	var result ipc.Result
	done, err := p.chunks.Accept(f, &result)
	if err != nil {
		return false
	}
	if done {
		p.done = true
		p.response <- result
	}
	return true
}
