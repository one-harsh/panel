package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/protocol/jsonrpc"
)

type Conn interface {
	RoundTrip(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error)
	Close(ctx context.Context) error
}

// TODO: the bounds on what an adapter logs are a first guess; measurement
// settles them.
const (
	maxLogLine = 4 << 10
	maxLog     = 256 << 10
	maxSaid    = 2 << 10
)

type Process struct {
	cmd     *exec.Cmd
	stream  *jsonrpc.Stream
	flush   func()
	said    func() string
	timeout time.Duration
	log     *logging.BoundLogger

	answered atomic.Bool
	closing  sync.Once
	closed   error
}

// How one adapter's program is run: what it is given, and where what it
// writes to standard error goes.
type program struct {
	command []string
	env     []string
	stderr  io.Writer
	flush   func()
	said    func() string
	timeout time.Duration
}

func launch(ctx context.Context, surface settings.Surface, mask masker, logger *logging.Logger) (*Process, error) {
	log := logger.WithContext(ctx)
	forwarder := &forwarder{
		mask:     mask,
		line:     func(text string) { log.Info("adapter log", logging.Line(text)) },
		cutShort: func(dropped int) { log.Warn("adapter log cut short", logging.Bytes(dropped)) },
	}
	return run(program{
		command: surface.Command,
		env:     present(surface.Environment),
		stderr:  forwarder,
		flush:   forwarder.flush,
		said:    forwarder.said,
		timeout: surface.Timeout,
	}, log)
}

func run(prog program, log *logging.BoundLogger) (*Process, error) {
	p := &Process{timeout: prog.timeout, log: log, flush: prog.flush, said: prog.said}
	p.cmd = &exec.Cmd{
		// An absolute path is run as it is: exec.Cmd looks nothing up when
		// Path is set directly.
		Path:      prog.command[0],
		Args:      slices.Clone(prog.command),
		Env:       prog.env,
		Stderr:    prog.stderr,
		WaitDelay: prog.timeout,
	}
	stdin, err := p.cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("adapter: %w", err)
	}
	stdout, err := p.cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("adapter: %w", err)
	}
	if err := p.cmd.Start(); err != nil {
		return nil, fmt.Errorf("adapter: starting %s: %w", prog.command[0], err)
	}
	log.Info("adapter started")
	p.stream = jsonrpc.NewStream(stdout, stdin)
	return p, nil
}

func (p *Process) RoundTrip(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
	answer, err := p.stream.RoundTrip(ctx, call)
	if !errors.Is(err, jsonrpc.ErrBroken) {
		p.answered.Store(true)
		return answer, err
	}
	if p.answered.Load() || ctx.Err() != nil {
		return nil, err
	}
	// An adapter that cannot start says why on standard error alone. All of it
	// has arrived only once the adapter has exited.
	_ = p.Close(ctx)
	if said := p.said(); said != "" {
		return nil, fmt.Errorf("the adapter stopped before it answered, and printed: %s (%w)", said, err)
	}
	return nil, err
}

func (p *Process) Close(ctx context.Context) error {
	p.closing.Do(func() { p.closed = p.close(ctx) })
	return p.closed
}

// The protocol ends a session by closing the adapter's input; one that does
// not exit within its timeout is stopped.
func (p *Process) close(ctx context.Context) error {
	_ = p.stream.Close(ctx)
	exited := make(chan error, 1)
	go func() { exited <- p.cmd.Wait() }()
	timer := time.NewTimer(p.timeout)
	defer timer.Stop()
	var err error
	select {
	case err = <-exited:
	case <-timer.C:
		p.log.Warn("adapter did not exit in time; stopping it", logging.Duration(p.timeout))
		_ = p.cmd.Process.Kill()
		err = <-exited
	case <-ctx.Done():
		_ = p.cmd.Process.Kill()
		err = <-exited
	}
	p.flush()
	if err != nil {
		p.log.Warn("adapter exited with an error", logging.Error(err))
		return fmt.Errorf("adapter: %w", err)
	}
	p.log.Info("adapter exited")
	return nil
}

type forwarder struct {
	mu       sync.Mutex
	mask     masker
	line     func(text string)
	cutShort func(dropped int)
	pending  []byte
	skipping bool
	written  int
	dropped  int
	last     string
}

func (f *forwarder) Write(chunk []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending = append(f.pending, chunk...)
	for {
		end := bytes.IndexByte(f.pending, '\n')
		if end < 0 {
			break
		}
		if !f.skipping {
			f.emit(f.pending[:end])
		}
		f.skipping = false
		f.pending = f.pending[end+1:]
	}
	// A line past the bound is logged cut and the rest of it dropped, rather
	// than split, so a value to mask is never cut in two before it is masked.
	if len(f.pending) > maxLogLine && !f.skipping {
		f.emit(f.pending)
		f.skipping = true
	}
	if f.skipping {
		f.pending = f.pending[:0]
	}
	return len(chunk), nil
}

func (f *forwarder) emit(line []byte) {
	text := untrusted(f.mask.text(strings.TrimRight(string(line), "\r")))
	if strings.TrimSpace(text) == "" {
		return
	}
	if len(text) > maxLogLine {
		cut := maxLogLine
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "…"
	}
	f.last = tail(f.last+"\n"+text, maxSaid)
	if f.written+len(text) > maxLog {
		f.dropped += len(text)
		return
	}
	f.written += len(text)
	f.line(text)
}

func (f *forwarder) said() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.TrimSpace(f.last)
}

func tail(text string, most int) string {
	from := max(len(text)-most, 0)
	for from < len(text) && !utf8.RuneStart(text[from]) {
		from++
	}
	return text[from:]
}

func (f *forwarder) flush() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.skipping {
		f.emit(f.pending)
	}
	f.pending = nil
	if f.dropped > 0 {
		f.cutShort(f.dropped)
		f.dropped = 0
	}
}
