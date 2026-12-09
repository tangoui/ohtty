package transport

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"golang.org/x/crypto/ssh"
)

// Process adapts an authenticated remote shell to the terminal host's process interface.
type Process struct {
	*FileService
	probe         bool
	target        *ssh.Client
	tools         *remoteTools
	ctx           context.Context
	cancel        context.CancelFunc
	reader        *io.PipeReader
	writer        *io.PipeWriter
	done          chan struct{}
	retry         chan bool
	mu            sync.Mutex
	status        model.SSHStatus
	statusMessage error
	questionKey   string
	answer        chan []string
	cols, rows    int
	session       *ssh.Session
	input         io.WriteCloser
	code          int
	generation    uint64
}

type Options struct {
	Command        []string
	Chain          []model.SSHHost
	KnownHosts     string
	LockKnownHosts func() (func(), error)
	Secret         func(string) (string, error)
	ShellRC        string
	ColorFGBG      string
	Directory      string
}

// TestConnection checks the SSH handshake and authentication without opening a shell.
func TestConnection(ctx context.Context, options Options) error {
	process := &Process{probe: true}
	connection, err := process.connect(ctx, options)
	if err != nil {
		return err
	}
	connection.Close()
	return nil
}

func Start(options Options) *Process {
	ctx, cancel := context.WithCancel(context.Background())
	reader, writer := io.Pipe()
	p := &Process{tools: newRemoteTools(), ctx: ctx, cancel: cancel, reader: reader, writer: writer, done: make(chan struct{}), retry: make(chan bool, 1), cols: 80, rows: 24}
	p.FileService = &FileService{tools: p.tools, ctx: ctx, open: p.openSFTP}
	go p.run(options)
	return p
}

func (p *Process) Read(data []byte) (int, error) { return p.reader.Read(data) }
func (p *Process) Write(data []byte) (int, error) {
	p.mu.Lock()
	input := p.input
	p.mu.Unlock()
	if input == nil {
		return len(data), nil
	}
	_, _ = input.Write(data)
	return len(data), nil
}
func (p *Process) Close() error           { p.cancel(); return p.reader.Close() }
func (p *Process) Signal(os.Signal) error { return p.Close() }
func (p *Process) Wait() (int, error)     { <-p.done; return p.code, nil }
func (p *Process) Resize(cols, rows, _, _ int) error {
	p.mu.Lock()
	p.cols, p.rows = cols, rows
	session := p.session
	p.mu.Unlock()
	if session != nil {
		_ = session.WindowChange(rows, cols)
	}
	return nil
}

func (p *Process) Status() model.SSHStatus {
	return p.StatusFor(i18n.Chinese)
}

func (p *Process) StatusFor(language i18n.Language) model.SSHStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	status := p.status
	if p.statusMessage != nil {
		status.Message = i18n.ErrorText(language, p.statusMessage)
	}
	if p.questionKey != "" && status.PromptID != 0 {
		status.Questions = []string{i18n.T(language, p.questionKey)}
	}
	return status
}

func (p *Process) SetAnswer(id uint64, values []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.answer == nil || id != p.status.PromptID || len(values) != len(p.status.Questions) {
		return i18n.NewError("backend.authRequestEnded")
	}
	for _, answer := range values {
		if len(answer) > 8192 {
			return i18n.NewError("backend.authInputTooLong")
		}
	}
	select {
	case p.answer <- values:
		return nil
	default:
		return i18n.NewError("backend.authRequestSubmitted")
	}
}

func (p *Process) Retry(legacy bool) {
	select {
	case p.retry <- legacy:
	default:
	}
}

func (p *Process) stage(stage string, message error) {
	p.mu.Lock()
	p.status = model.SSHStatus{Stage: stage}
	p.statusMessage = message
	p.questionKey = ""
	p.mu.Unlock()
}

func (p *Process) prompt(ctx context.Context, stage, message string, questions []string) ([]string, error) {
	return p.promptWithQuestionKey(ctx, stage, message, questions, "")
}

func (p *Process) promptWithQuestionKey(ctx context.Context, stage, message string, questions []string, questionKey string) ([]string, error) {
	if p.probe {
		return nil, i18n.NewError("backend.authRequiresTerminal")
	}
	if len(questions) == 0 {
		return nil, nil
	}
	if len(questions) > 16 {
		return nil, i18n.NewError("backend.authTooManyPrompts")
	}
	p.mu.Lock()
	p.generation++
	answers := make(chan []string, 1)
	p.answer = answers
	p.status = model.SSHStatus{Stage: stage, Message: message, PromptID: p.generation, Questions: questions}
	p.statusMessage = nil
	p.questionKey = questionKey
	p.mu.Unlock()
	defer func() { p.mu.Lock(); p.answer = nil; p.status.PromptID = 0; p.status.Questions = nil; p.mu.Unlock() }()
	select {
	case result := <-answers:
		return result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *Process) run(options Options) {
	defer close(p.done)
	defer p.writer.Close()
	reconnect := false
	var forwardRules []model.SSHForward
	if len(options.Chain) != 0 && len(options.Command) == 0 {
		forwardRules = options.Chain[len(options.Chain)-1].ForwardRules
	}
	var retryUntil time.Time
	for p.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(p.ctx, 125*time.Second)
		connection, err := p.connect(ctx, options)
		cancel()
		if err != nil {
			if reconnect && errors.Is(err, errNetwork) && time.Now().Before(retryUntil) {
				p.stage("reconnecting", i18n.NewError("backend.sshWaitingOnline"))
				if sleep(p.ctx, time.Second) {
					continue
				}
				return
			}
			p.stage("failed", err)
			select {
			case <-p.ctx.Done():
				return
			case legacy := <-p.retry:
				if legacy && len(options.Chain) > 0 {
					options.Chain[len(options.Chain)-1].Legacy = true
				}
				continue
			}
		}
		if reconnect {
			_, _ = io.WriteString(p.writer, "\r\n─── SSH 已重连，已打开新 Shell ───\r\n")
		}
		p.mu.Lock()
		p.target = connection.target
		p.mu.Unlock()
		p.restoreForwards(forwardRules)
		code, lost := p.shell(connection, options)
		p.mu.Lock()
		p.target = nil
		p.mu.Unlock()
		connection.Close()
		forwardRules = p.stopForwards()
		if !lost || p.ctx.Err() != nil || len(options.Command) != 0 || options.Chain[len(options.Chain)-1].DisableReconnect {
			p.code = code
			return
		}
		p.stage("reconnecting", i18n.NewError("backend.sshReconnecting"))
		if !sleep(p.ctx, time.Second) {
			return
		}
		retryUntil = time.Now().Add(25 * time.Second)
		reconnect = true
	}
}

func sleep(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
