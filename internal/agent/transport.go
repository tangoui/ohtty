package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/childproc"
	"github.com/tangoui/ohtty/internal/envscrub"
)

type JSONProcess struct {
	input   io.WriteCloser
	output  *bufio.Scanner
	command *exec.Cmd
	done    chan struct{}
	writeMu sync.Mutex
	once    sync.Once
	err     error
}

func StartJSONProcess(ctx context.Context, request StartRequest, args []string) (*JSONProcess, error) {
	if !filepath.IsAbs(request.Instance.Path) || !filepath.IsAbs(request.Directory) {
		return nil, errors.New("absolute agent executable and directory required")
	}
	cmd := childproc.Background(exec.CommandContext(ctx, request.Instance.Path, args...))
	cmd.Dir = request.Directory
	if request.Env == nil {
		cmd.Env = envscrub.Environ()
	} else {
		cmd.Env = envscrub.Filter(request.Env)
	}
	if request.Instance.SearchPath != "" {
		cmd.Env = append(cmd.Env, "PATH="+request.Instance.SearchPath)
	}
	cmd.WaitDelay = time.Second
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		input.Close()
		output.Close()
		return nil, err
	}
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 32<<10), 2<<20)
	return &JSONProcess{input: input, output: scanner, command: cmd, done: make(chan struct{})}, nil
}

func (p *JSONProcess) PID() int { return p.command.Process.Pid }

func (p *JSONProcess) Write(value any) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	return json.NewEncoder(p.input).Encode(value)
}

func (p *JSONProcess) Read(visit func(json.RawMessage)) {
	defer close(p.done)
	for p.output.Scan() {
		frame := p.output.Bytes()
		if json.Valid(frame) {
			visit(frame)
		}
	}
	p.err = p.output.Err()
	p.closeInput()
	p.err = errors.Join(p.err, p.command.Wait())
}

func (p *JSONProcess) Done() <-chan struct{} { return p.done }

func (p *JSONProcess) closeInput() {
	p.once.Do(func() { _ = p.input.Close() })
}

func (p *JSONProcess) Release(ctx context.Context) error {
	p.closeInput()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return p.err
	}
}
