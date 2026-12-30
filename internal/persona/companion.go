package persona

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/one-harsh/panel/internal/companion"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/protocol/jsonrpc"
)

type Companion struct {
	Command string
	Logger  *logging.Logger
}

func (c Companion) Run(ctx context.Context, a Assignment, box Toolbox) (Result, error) {
	if err := a.check(); err != nil {
		return Result{}, err
	}
	if !filepath.IsAbs(c.Command) {
		return Result{}, errors.New("companion: expected an absolute program path")
	}
	dir, err := os.MkdirTemp("", "panel-companion-")
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	process, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(process, c.Command)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH")}
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 3 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return Result{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return Result{}, err
	}
	if err := cmd.Start(); err != nil {
		return Result{}, err
	}
	stream := jsonrpc.NewStream(stdout, stdin)
	result, err := c.Exchange(ctx, stream, a, box)
	_ = stream.Close(ctx)
	cancel()
	_ = cmd.Wait()
	return result, err
}

func (c Companion) Exchange(ctx context.Context, stream *jsonrpc.Stream, a Assignment, box Toolbox) (Result, error) {
	log := c.Logger.WithContext(ctx)
	log.Info("companion started")
	var result Result
	allowance := newAllowance(a.Budget, time.Now())
	persona := run{box: box, definitions: box.Definitions(), log: log}
	method := "start"
	var params any = companion.Assignment{
		Model: a.Model, Effort: a.Effort, Charter: a.Charter.String(),
		Opening: a.Opening, Task: a.Task, Tools: persona.definitions,
	}
	for id := 1; ; id++ {
		data, err := json.Marshal(params)
		if err != nil {
			return result, err
		}
		reply, err := stream.RoundTrip(ctx, &jsonrpc.Call{ID: json.RawMessage(strconv.Itoa(id)), Method: method, Params: data})
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		var event companion.Event
		if err == nil {
			err = json.Unmarshal(reply, &event)
		}
		if err != nil {
			log.Warn("companion stopped", logging.Error(err))
			if result.Shortfall == "" {
				result.Shortfall = "the companion stopped before the persona finished"
			}
			return result, nil
		}
		method, params = "next", nil
		if !event.Valid() {
			result.Shortfall = "the companion returned an invalid event"
			return result, nil
		}
		if event.Usage != nil {
			usage := *event.Usage
			if usage.InputTokens < result.Usage.InputTokens || usage.CachedTokens < result.Usage.CachedTokens ||
				usage.CacheWriteTokens < result.Usage.CacheWriteTokens || usage.OutputTokens < result.Usage.OutputTokens {
				result.Shortfall = "the companion's cumulative usage went backwards"
				return result, nil
			}
			result.Usage = usage
			result.Turns++
			allowance.charged = 0
			allowance.charge(usage)
			if result.Turns == 1 && a.Answered != nil {
				a.Answered()
			}
		}
		if what, reason := allowance.spent(time.Now()); reason != "" {
			persona.spentWhat = what
			result.RanOut, result.Shortfall = true, reason
		}
		switch {
		case event.Call != nil:
			params = persona.runCalls(ctx, result.Turns+1, []inference.ToolCall{*event.Call})[0].ToolResult
		case event.End:
			result.Finished = box.Finished() && !result.RanOut && result.Usage.OutputTokens > 0
			if !result.Finished && result.Shortfall == "" {
				result.Shortfall = "the companion ended without a declaration or usage"
			}
			log.Info("companion ended", logging.Turn(result.Turns))
			return result, nil
		}
	}
}
