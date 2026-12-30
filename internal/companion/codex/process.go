package codex

import (
	"context"
	"io"
	"os/exec"

	"github.com/one-harsh/panel/protocol/jsonrpc"
)

func Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	process := newProcess(ctx)
	defer process.close()
	s := server{open: process.open}
	return jsonrpc.Serve(ctx, in, out, s.handle)
}

type process struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
}

func newProcess(ctx context.Context) *process {
	ctx, cancel := context.WithCancel(ctx)
	return &process{
		cmd:    exec.CommandContext(ctx, "codex", "app-server", "--forced-login-method", "chatgpt"),
		cancel: cancel,
	}
}

func (p *process) open() (io.Writer, io.Reader, error) {
	stdin, err := p.cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	stdout, err := p.cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, nil, err
	}
	if err := p.cmd.Start(); err != nil {
		return nil, nil, err
	}
	return stdin, stdout, nil
}

func (p *process) close() {
	p.cancel()
	if p.cmd.Process != nil {
		_ = p.cmd.Wait()
	}
}
