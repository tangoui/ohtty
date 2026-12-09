package transport

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

const gitWriteHelperCommand = "ohtty git-write-helper"

func (p *Process) withGitWriteHelper(ctx context.Context, use func(io.Reader, io.Writer, uint64) error) error {
	client, err := p.currentClient()
	if err != nil {
		return err
	}
	session, err := client.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() { _ = session.Close() })
	defer stop()
	input, err := session.StdoutPipe()
	if err != nil {
		return err
	}
	output, err := session.StdinPipe()
	if err != nil {
		return err
	}
	defer output.Close()
	session.Stderr = io.Discard
	if err := session.Start(gitWriteHelperCommand); err != nil {
		return errors.Join(ipc.ErrGitHelperUnavailable, err)
	}
	caps, err := ipc.GitHelperHandshake(input, output)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.Join(ipc.ErrGitHelperUnavailable, err)
	}
	current, err := p.currentClient()
	if err != nil || current != client {
		return errors.New("SSH connection changed")
	}
	return use(input, output, caps)
}

func (p *Process) GitWriteCapabilities(ctx context.Context) (uint64, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var caps uint64
	err := p.withGitWriteHelper(ctx, func(_ io.Reader, _ io.Writer, supported uint64) error {
		caps = supported
		return nil
	})
	if errors.Is(err, ipc.ErrGitHelperUnavailable) {
		return 0, nil
	}
	return caps, err
}

func (p *Process) GitWrite(ctx context.Context, directory string, req ipc.GitWriteRequest, content io.Reader, prepare func(ipc.GitUndoPreparation, io.Reader) error) (ipc.GitWriteResult, error) {
	var reply ipc.GitWriteResult
	err := p.withGitWriteHelper(ctx, func(input io.Reader, output io.Writer, supported uint64) error {
		if supported&ipc.SSHGitWriteV1 == 0 {
			return ipc.ErrGitHelperUnavailable
		}
		var err error
		reply, err = ipc.CallRemoteGitWrite(input, output, ipc.Frame{}, directory, req, content, prepare)
		return err
	})
	if errors.Is(err, ipc.ErrGitHelperUnavailable) {
		return ipc.GitWriteResult{Status: ipc.GitWriteReadOnly, Code: "remote-write-unavailable"}, nil
	}
	return reply, err
}
