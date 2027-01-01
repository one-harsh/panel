package persona

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/one-harsh/panel/internal/companion"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	toolset "github.com/one-harsh/panel/internal/tools"
	"github.com/one-harsh/panel/protocol/jsonrpc"
)

// How long past its time a persona may take to declare what it found. The
// Convener leaves the same time free for closing turns.
const companionClosing = 3 * time.Minute

type Conn interface {
	RoundTrip(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error)
}

type Companion struct {
	Command    string
	Logger     *logging.Logger
	Transcript Transcript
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

// Exchange returns an error only for a cancelled review, as Runner does.
func (c Companion) Exchange(ctx context.Context, conn Conn, a Assignment, box Toolbox) (Result, error) {
	log := c.Logger.WithContext(ctx)
	log.Info("companion started")
	started := time.Now()
	tools := run{box: box, definitions: box.Definitions(), log: log}
	result, err := c.examine(ctx, conn, a, tools, newAllowance(a.Budget, started))
	if err != nil {
		return result, err
	}
	logEnd(log, result, time.Since(started))
	return result, nil
}

func (c Companion) examine(ctx context.Context, conn Conn, a Assignment, tools run, allowance *allowance) (result Result, err error) {
	calling := ctx
	if !a.Budget.Until.IsZero() {
		var stop context.CancelFunc
		calling, stop = context.WithDeadline(ctx, a.Budget.Until.Add(companionClosing))
		defer stop()
	}
	trace := companionTranscript{sink: c.Transcript, assignment: a, log: tools.log}
	if c.Transcript != nil {
		trace.tools = tools.toolNames()
	}
	defer func() { trace.end(result, err) }()
	var spent string
	closing := 0
	end := func(reason string) (Result, error) {
		if result.Finished = tools.box.Finished(); !result.Finished {
			result.Shortfall = cmp.Or(spent, reason)
		}
		return result, nil
	}
	method := "start"
	var params any = companion.Assignment{
		Persona: a.Persona, Model: a.Model, Effort: a.Effort, Charter: a.Charter.String(),
		Opening: a.Opening, Task: a.Task, Tools: tools.definitions,
		Transcript: c.Transcript != nil,
	}
	for id := 1; ; id++ {
		data, err := json.Marshal(params)
		if err != nil {
			return result, err
		}
		reply, err := conn.RoundTrip(calling, &jsonrpc.Call{ID: json.RawMessage(strconv.Itoa(id)), Method: method, Params: data})
		if ctx.Err() != nil {
			return result, fmt.Errorf("persona %s: %w", a.Persona, ctx.Err())
		}
		if calling.Err() != nil {
			result.RanOut = true
			return end(RanOutOfTime)
		}
		if err != nil {
			// A shortfall is published, and the companion's reason can name its
			// provider, so the reason goes to the log alone.
			tools.log.Error("companion stopped", logging.Error(err))
			return end("its companion stopped")
		}
		var event companion.Event
		if err := json.Unmarshal(reply, &event); err != nil || !event.Valid() {
			return end("its companion returned an invalid event")
		}
		method, params = "next", nil
		if event.Usage == nil {
			trace.observe(event)
		} else {
			usage := *event.Usage
			if usage.InputTokens < result.Usage.InputTokens || usage.CachedTokens < result.Usage.CachedTokens ||
				usage.CacheWriteTokens < result.Usage.CacheWriteTokens || usage.OutputTokens < result.Usage.OutputTokens {
				return end("its companion's cumulative usage went backwards")
			}
			trace.used(usage, result.Usage)
			result.Usage = usage
			result.Turns++
			allowance.charged = 0
			allowance.charge(usage)
			if result.Turns == 1 && a.Answered != nil {
				a.Answered()
			}
			if spent != "" {
				closing++
			}
			// A persona that has finished, or has had its closing turns, is
			// stopped here, because the companion would let it go on.
			if tools.box.Finished() {
				// Only this report accounts for the inference that called finish.
				// If another call, an end or a failure arrives first, returning
				// the previous balance could let another lens spend it twice.
				if left := allowance.left(); a.Pool != nil && left > 0 {
					a.Pool.Return(left)
				}
				return end(spent)
			}
			if closing > closingTurns {
				return end(spent)
			}
		}
		if spent == "" && !tools.box.Finished() {
			now := time.Now()
			if tools.spentWhat, spent = allowance.spent(now); spent != "" {
				if allowance.outOfTime(now) {
					tools.spentWhat, spent = "time", RanOutOfTime
				}
				result.RanOut = true
			}
		}
		switch {
		case event.Call != nil:
			// A late call can arrive before the usage for finish. Stop here
			// even if the call would otherwise put this lens back in the queue.
			if tools.box.Finished() {
				return end("")
			}

			// A usage update can arrive after the next inference has started.
			// Wait only on a read, when the companion needs our reply. Waiting
			// earlier would release the seat while it still works and could
			// hold up a declaration or finish that needs no grant.
			if tools.spentWhat == "budget" && a.Pool != nil {
				kind, known := tools.box.Kind(event.Call.Name)
				if known && kind == toolset.KindRead {
					allowance.awaitGrant(ctx, a.Pool, tools.log)
					if ctx.Err() != nil {
						return result, fmt.Errorf("persona %s: %w", a.Persona, ctx.Err())
					}
					if allowance.outOfTime(time.Now()) {
						tools.spentWhat, spent = "time", RanOutOfTime
					} else if allowance.left() > 0 {
						tools.spentWhat, spent = "", ""
						result.RanOut = false
						closing = 0
					} else {
						a.Pool = nil
					}
				}
			}
			receipt := tools.runCalls(ctx, result.Turns+1, []inference.ToolCall{*event.Call})[0]
			params = receipt.ToolResult
			trace.answered(receipt)
		case event.End:
			if result.Usage.OutputTokens == 0 {
				result.Shortfall = "its companion reported no usage"
				return result, nil
			}
			return end("it ended without finishing")
		}
	}
}

// Usage is cumulative. Extend the allowance so each grant pays off any
// excess before the persona can read again.
func (a *allowance) awaitGrant(ctx context.Context, pool Pool, log *logging.BoundLogger) {
	if !a.budget.Until.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, a.budget.Until)
		defer cancel()
	}
	log.Info("persona waiting for more budget")
	for a.left() <= 0 && ctx.Err() == nil {
		select {
		case grant, ok := <-pool.Wait(ctx):
			if !ok {
				return
			}
			log.Info("persona given more budget", logging.Granted(grant.Tokens))
			a.budget.Tokens += grant.Tokens
		case <-ctx.Done():
			return
		}
	}
}
