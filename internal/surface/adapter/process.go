package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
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
)

type Process struct {
	cmd     *exec.Cmd
	stream  *jsonrpc.Stream
	flush   func()
	timeout time.Duration
	log     *logging.BoundLogger
}

// How one adapter's program is run: what it is given, and where what it
// writes to standard error goes.
type program struct {
	command []string
	env     []string
	stderr  io.Writer
	flush   func()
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
		env:     passed(surface.Environment, log),
		stderr:  forwarder,
		flush:   forwarder.flush,
		timeout: surface.Timeout,
	}, log)
}

func run(prog program, log *logging.BoundLogger) (*Process, error) {
	p := &Process{timeout: prog.timeout, log: log, flush: prog.flush}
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

// The adapter gets the variables listed and nothing else of Panel's
// environment: an empty list is an empty environment, never Panel's own.
func passed(names []string, log *logging.BoundLogger) []string {
	env := []string{}
	for _, name := range names {
		value, ok := os.LookupEnv(name)
		if !ok {
			log.Warn("a variable the adapter is given is not set", logging.Variable(name))
			continue
		}
		env = append(env, name+"="+value)
	}
	return env
}

func (p *Process) RoundTrip(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
	return p.stream.RoundTrip(ctx, call)
}

// The protocol ends a session by closing the adapter's input; one that does
// not exit within its timeout is stopped.
func (p *Process) Close(ctx context.Context) error {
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
	if f.written+len(text) > maxLog {
		f.dropped += len(text)
		return
	}
	f.written += len(text)
	f.line(text)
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
