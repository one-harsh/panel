package persona

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/inference/instruction"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

const (
	// Enough to overlap slow searches without flooding git.
	maxConcurrentReads = 8
	// Once the budget is spent, a persona gets these turns to declare what it
	// has. They are not charged to the budget: declaring is the way out, and
	// what it found is lost without it.
	closingTurns = 3
	// A closing turn is charged outside the allowance, so the allowance
	// cannot size its reply.
	closingOutputTokens = 16_000
	// A turn that calls no tool declares nothing. The first is answered with a
	// reminder; the second ends the persona.
	silentTurns = 2
	// Some providers refuse a request for no output at all.
	keepAliveOutputTokens = 1
)

// What a persona may call, and whether it has finished.
type Toolbox interface {
	Definitions() []inference.Tool
	Kind(name string) (tools.Kind, bool)
	Run(ctx context.Context, name string, input json.RawMessage) (string, error)
	Finished() bool
}

type Budget struct {
	// Counts what the provider did not reuse: fresh input, input stored for
	// reuse, and output. Reused input is left out, or every turn would be
	// charged again for the whole conversation before it.
	Tokens int
	// When the persona stops examining; zero for no limit. It is checked
	// before each turn, as tokens are, so the closing turns come after it.
	Until time.Time
	// When the personas waiting on this one start losing time to it; zero
	// when none wait. It never stops the persona: from it, the persona is
	// told more and more often that every minute it takes is theirs.
	Awaited time.Time
}

type Assignment struct {
	Persona   string
	Lens      review.Lens
	Partition review.PartitionID
	Model     string
	// Who the persona is, sent where the model takes its instructions. The
	// opening, which carries the material it examines, starts its first
	// message, and the task follows.
	Charter       instruction.Text
	Opening       []inference.Segment
	Task          string
	OutputCeiling int
	Effort        string
	Budget        Budget
	// Called once, when the first answer arrives: by then the opening is
	// stored, so personas sharing it can start and reuse it.
	Answered func()
	// Nil for a persona that closes as soon as its budget is spent, as the
	// Scout and the Synthesizer do: nothing is returned while they run.
	Pool Pool
	// Shorter than the provider keeps what it stored, so the store outlives
	// a persona's wait for more budget.
	KeepAlive time.Duration
}

type Pool interface {
	// The channel delivers one grant, or closes when none will come.
	Wait(ctx context.Context) <-chan Grant
	Return(tokens int)
}

type Grant struct {
	Tokens int
}

func (a Assignment) check() error {
	switch {
	case a.Persona == "":
		return errors.New("persona: an assignment names its persona")
	case a.Model == "":
		return errors.New("persona: an assignment names its model")
	case strings.TrimSpace(a.Charter.String()) == "":
		return errors.New("persona: an assignment carries its charter")
	case strings.TrimSpace(a.Task) == "":
		return errors.New("persona: an assignment carries its task")
	case a.Budget.Tokens <= 0:
		return errors.New("persona: an assignment's budget must be greater than zero")
	}
	return nil
}

type Result struct {
	Finished bool
	// Why the persona ended without finishing; empty when it finished. What it
	// declared before then still counts.
	Shortfall string
	// Its budget or the review's time ran out, rather than the model failing.
	RanOut bool
	Turns  int
	Usage  inference.Usage
}

type Runner struct {
	provider inference.Provider
	// Nil when the operator has not turned transcripts on.
	transcript Transcript
	logger     *logging.Logger
	now        func() time.Time
	after      func(time.Duration) <-chan time.Time
}

func NewRunner(provider inference.Provider, transcript Transcript, logger *logging.Logger) *Runner {
	return &Runner{provider: provider, transcript: transcript, logger: logger, now: time.Now, after: time.After}
}

// Run returns an error only for an assignment it cannot start and for a
// cancelled review. Anything else that ends a persona early is a shortfall.
func (r *Runner) Run(ctx context.Context, assignment Assignment, box Toolbox) (Result, error) {
	if err := assignment.check(); err != nil {
		return Result{}, err
	}
	if assignment.OutputCeiling <= 0 {
		return Result{}, errors.New("persona: an assignment's output limit must be greater than zero")
	}
	if assignment.Pool != nil && assignment.KeepAlive <= 0 {
		return Result{}, errors.New("persona: an assignment that may wait for more budget keeps what was stored for it alive")
	}
	run := &run{
		runner:      r,
		assignment:  assignment,
		box:         box,
		definitions: box.Definitions(),
		// The caller binds the persona's fields: its own lines after the run
		// need them too, and binding them again here would only copy them.
		log: r.logger.WithContext(ctx),
	}
	return run.execute(ctx)
}

type run struct {
	runner      *Runner
	assignment  Assignment
	box         Toolbox
	definitions []inference.Tool
	log         *logging.BoundLogger

	talk      exchange
	allowance *allowance
	result    Result
	// What ran out, once the persona is closing; empty while it examines.
	spentWhat string
	silent    int

	lastRequest time.Time
	lastPrompt  int
}

func (r *run) execute(ctx context.Context) (Result, error) {
	start := r.runner.now()
	r.allowance = newAllowance(r.assignment.Budget, start)
	r.record(Entry{
		Event: EventStart, Model: r.assignment.Model, Charter: r.assignment.Charter.String(),
		Opening: openingText(r.assignment.Opening), Tools: r.toolNames(),
	})
	r.talk.say(r.assignment.Task)

	result, err := r.examine(ctx)
	if r.assignment.Pool != nil {
		if left := r.allowance.left(); left > 0 {
			r.assignment.Pool.Return(left)
		}
	}
	if err != nil {
		return result, err
	}
	r.record(Entry{Event: EventEnd, Finished: result.Finished, Shortfall: result.Shortfall, Usage: usageOf(result.Usage)})
	logEnd(r.log, result, r.runner.now().Sub(start))
	return result, nil
}

func logEnd(log *logging.BoundLogger, result Result, took time.Duration) {
	fields := append(logging.Tokens(result.Usage.InputTokens, result.Usage.CachedTokens, result.Usage.CacheWriteTokens, result.Usage.OutputTokens),
		logging.Turn(result.Turns), logging.Duration(took))
	if result.Finished {
		log.Info("persona finished", fields...)
	} else {
		log.Warn("persona fell short: "+result.Shortfall, fields...)
	}
}

// A persona examines until it finishes, stops, or spends its allowance; then
// it closes, declaring what it found.
func (r *run) examine(ctx context.Context) (Result, error) {
	for {
		if what, shortfall := r.allowance.spent(r.runner.now()); what != "" {
			if what == "budget" && r.assignment.Pool != nil && !r.allowance.outOfTime(r.runner.now()) {
				granted, err := r.wait(ctx)
				if err != nil {
					return r.result, err
				}
				if granted {
					continue
				}
				// A wait the review's time ended is why the persona ends, not
				// its budget.
				if r.allowance.outOfTime(r.runner.now()) {
					what, shortfall = "time", ranOutOfTime
				}
			}
			return r.close(ctx, what, shortfall)
		}
		if notice := r.allowance.notice(r.runner.now(), r.declareTools()); notice != "" {
			r.log.Info("persona told where its budget stands", logging.Duration(r.runner.now().Sub(r.allowance.started)))
			r.talk.say(notice)
		}
		// Spent is checked before every turn, so what is left is positive.
		if ended, err := r.turn(ctx, min(r.allowance.left(), r.assignment.OutputCeiling)); ended || err != nil {
			return r.result, err
		}
	}
}

func (r *run) close(ctx context.Context, what, shortfall string) (Result, error) {
	r.spentWhat = what
	r.result.RanOut = true
	r.talk.say(fmt.Sprintf("Your %s is spent: from now on, nothing but %s will run. "+
		"Declare what you have found, and end your work.", what, r.declareTools()))
	for range closingTurns {
		if ended, err := r.turn(ctx, min(closingOutputTokens, r.assignment.OutputCeiling)); ended || err != nil {
			return r.result, err
		}
	}
	return r.shortfall(shortfall), nil
}

func (r *run) wait(ctx context.Context) (bool, error) {
	r.log.Info("persona waiting for more budget")
	var timeUp <-chan time.Time
	if until := r.assignment.Budget.Until; !until.IsZero() {
		timeUp = r.runner.after(until.Sub(r.runner.now()))
	}
	grants := r.assignment.Pool.Wait(ctx)
	for {
		// The pool's answer comes before a keep-alive or the deadline due at
		// the same moment: a keep-alive then would only be thrown away.
		var grant Grant
		answered, ok := false, false
		select {
		case grant, ok = <-grants:
			answered = true
		default:
		}
		if !answered {
			select {
			case grant, ok = <-grants:
			case <-r.runner.after(r.lastRequest.Add(r.assignment.KeepAlive).Sub(r.runner.now())):
				if err := r.keepAlive(ctx); err != nil {
					return false, err
				}
				continue
			case <-timeUp:
				r.log.Info("persona stopped waiting: the review's time is up")
				return false, nil
			case <-ctx.Done():
				return false, fmt.Errorf("persona %s: %w", r.assignment.Persona, ctx.Err())
			}
		}
		if !ok {
			r.log.Info("persona given no more budget")
			return false, nil
		}
		if r.settle(grant) {
			return true, nil
		}
		// Each channel delivers one grant, so a persona still in debt joins
		// the queue again.
		grants = r.assignment.Pool.Wait(ctx)
	}
}

// A grant first pays what the last turn charged past the allowance, then
// backfills it. Only what is left to spend is announced.
func (r *run) settle(grant Grant) bool {
	tokens := grant.Tokens + r.allowance.left()
	r.log.Info("persona given more budget", logging.Granted(grant.Tokens))
	if tokens <= 0 {
		r.allowance.budget.Tokens += grant.Tokens
		return false
	}
	r.allowance = newAllowance(Budget{Tokens: tokens, Until: r.assignment.Budget.Until}, r.runner.now())
	// Personas share inputs, never reasoning: the notice says how much was
	// given, never whose it was, so none learns another's progress.
	r.talk.say(fmt.Sprintf("You have been given about %d more tokens.", tokens))
	return true
}

// What comes back is thrown away: a keep-alive is no turn, so it adds nothing
// to the conversation, and it is charged to the persona's usage, never its
// allowance.
func (r *run) keepAlive(ctx context.Context) error {
	r.lastRequest = r.runner.now()
	response, err := r.runner.provider.Complete(ctx, r.request(keepAliveOutputTokens))
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("persona %s: %w", r.assignment.Persona, ctx.Err())
		}
		r.log.Warn("keep-alive request failed", logging.Error(err))
		r.use(spentBy(err))
		return nil
	}
	r.use(response.Usage)
	r.record(Entry{Event: EventKeepAlive, Usage: usageOf(response.Usage)})
	usage := response.Usage
	if usage.CachedTokens*10 < r.lastPrompt*9 {
		r.log.Warn("keep-alive found most of the stored conversation gone from the provider",
			logging.Tokens(usage.InputTokens, usage.CachedTokens, usage.CacheWriteTokens, usage.OutputTokens)...)
	}
	r.lastPrompt = prompted(usage)
	return nil
}

func (r *run) request(maxOutputTokens int) inference.Request {
	return inference.Request{
		Model:           r.assignment.Model,
		Instructions:    r.assignment.Charter,
		Opening:         r.assignment.Opening,
		Messages:        r.talk.messages,
		Tools:           r.definitions,
		MaxOutputTokens: maxOutputTokens,
		Effort:          r.assignment.Effort,
	}
}

// One request and what follows from its reply. It reports whether the
// persona ended, finished or short.
func (r *run) turn(ctx context.Context, limit int) (bool, error) {
	turn := r.result.Turns + 1
	r.record(Entry{Event: EventSent, Turn: turn, Blocks: blocksOf(r.talk.sent())})
	r.lastRequest = r.runner.now()
	response, err := r.runner.provider.Complete(ctx, r.request(limit))
	if err != nil {
		if ctx.Err() != nil {
			return true, fmt.Errorf("persona %s: %w", r.assignment.Persona, ctx.Err())
		}
		r.log.Error("model request failed", logging.Turn(turn), logging.Error(err))
		spent := spentBy(err)
		if r.spentWhat == "" {
			r.allowance.charge(spent)
		}
		r.use(spent)
		r.shortfall(requestFailed(err))
		return true, nil
	}
	r.charge(response.Usage)
	r.lastPrompt = prompted(response.Usage)
	if r.result.Turns == 1 && r.assignment.Answered != nil {
		r.assignment.Answered()
	}
	r.record(Entry{Event: EventReceived, Turn: turn, Blocks: blocksOf(response.Content), Stop: response.Stop, Usage: usageOf(response.Usage)})

	switch response.Stop {
	case inference.StopRefused:
		r.shortfall("its model refused to continue")
		return true, nil
	case inference.StopOutputLimit:
		// A reply cut off by what the allowance had left is the allowance
		// running out mid-reply, not a shortfall. Its tool calls may be
		// incomplete, so it is dropped, and the loop goes on to spent.
		// Only a reply that wrote all it was allowed was cut off by the
		// allowance: one stopped short of it met a ceiling of the provider's
		// below max_output_tokens, which no allowance would lift.
		written := response.Usage.OutputTokens
		if r.spentWhat == "" && limit < r.assignment.OutputCeiling && written >= limit {
			r.log.Info("reply cut off by the allowance", logging.Turn(turn), logging.OutputLimit(limit))
			return false, nil
		}
		if written < limit {
			r.shortfall(fmt.Sprintf("the provider cut a reply off at %d tokens, below the output limit of %d", written, limit))
			return true, nil
		}
		r.shortfall(fmt.Sprintf("a reply ran past the output limit of %d tokens", limit))
		return true, nil
	}

	r.talk.reply(response.Content)
	calls := toolCalls(response.Content)
	if len(calls) == 0 {
		r.silent++
		if r.silent == silentTurns {
			r.shortfall("it twice ended a turn without calling a tool, and never finished")
			return true, nil
		}
		r.talk.say(fmt.Sprintf("Your reply called no tool. Only what you declare through %s counts, and you have not finished. "+
			"Declare what you have found, and end your work.", r.declareTools()))
		return false, nil
	}

	for _, result := range r.runCalls(ctx, turn, calls) {
		r.talk.add(result)
	}
	if r.box.Finished() {
		r.result.Finished = true
		return true, nil
	}
	return false, nil
}

func (r *run) charge(usage inference.Usage) {
	r.result.Turns++
	if r.spentWhat == "" {
		r.allowance.charge(usage)
	}
	r.use(usage)
}

func spentBy(err error) inference.Usage {
	var failed *inference.Error
	if errors.As(err, &failed) {
		return failed.Spent
	}
	return inference.Usage{}
}

// A shortfall is published, and a provider's error can name it, so only the
// kind of failure is given here. The log has the error itself.
func requestFailed(err error) string {
	var failed *inference.Error
	if errors.As(err, &failed) {
		return "its model request failed: " + string(failed.Kind)
	}
	return "its model request failed"
}

func (r *run) use(usage inference.Usage) {
	r.result.Usage.InputTokens += usage.InputTokens
	r.result.Usage.CachedTokens += usage.CachedTokens
	r.result.Usage.CacheWriteTokens += usage.CacheWriteTokens
	r.result.Usage.OutputTokens += usage.OutputTokens
}

func prompted(usage inference.Usage) int {
	return usage.InputTokens + usage.CachedTokens + usage.CacheWriteTokens
}

func (r *run) shortfall(reason string) Result {
	r.result.Shortfall = reason
	return r.result
}

// Reads run together, then declarations in the order asked, so a finding may
// cite what a read in the same reply returned. Results go back in the order
// the calls were made.
func (r *run) runCalls(ctx context.Context, turn int, calls []inference.ToolCall) []inference.Block {
	results := make([]inference.Block, len(calls))
	var reads, declares []int
	for i, call := range calls {
		kind, known := r.box.Kind(call.Name)
		switch {
		case !known:
			results[i] = failed(call, fmt.Sprintf("there is no tool named %q", call.Name))
		case kind == tools.KindRead && r.spentWhat != "":
			results[i] = failed(call, fmt.Sprintf("not run: your %s is spent, and nothing but %s will run", r.spentWhat, r.declareTools()))
		case kind == tools.KindRead:
			reads = append(reads, i)
		default:
			declares = append(declares, i)
		}
	}

	var wg sync.WaitGroup
	slots := make(chan struct{}, maxConcurrentReads)
	for _, i := range reads {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			results[i] = r.call(ctx, turn, calls[i])
		}()
	}
	wg.Wait()
	for _, i := range declares {
		results[i] = r.call(ctx, turn, calls[i])
	}
	return results
}

func (r *run) call(ctx context.Context, turn int, call inference.ToolCall) (result inference.Block) {
	defer func() {
		if recovered := recover(); recovered != nil {
			r.log.Error("tool panicked", logging.Tool(call.Name), logging.Turn(turn),
				logging.Error(fmt.Errorf("%v\n%s", recovered, debug.Stack())))
			result = failed(call, "the tool failed unexpectedly and did not complete")
		}
	}()
	out, err := r.box.Run(ctx, call.Name, call.Input)
	if err != nil {
		return failed(call, err.Error())
	}
	return inference.Block{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: call.ID, Content: out}}
}

func failed(call inference.ToolCall, message string) inference.Block {
	return inference.Block{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: call.ID, Content: message, IsError: true}}
}

func toolCalls(content []inference.Block) []inference.ToolCall {
	var calls []inference.ToolCall
	for _, block := range content {
		if block.Kind == inference.BlockToolCall {
			calls = append(calls, block.ToolCall)
		}
	}
	return calls
}

func (r *run) toolNames() []string {
	names := make([]string, 0, len(r.definitions))
	for _, definition := range r.definitions {
		names = append(names, definition.Name)
	}
	return names
}

func (r *run) declareTools() string {
	var names []string
	for _, definition := range r.definitions {
		if kind, _ := r.box.Kind(definition.Name); kind == tools.KindDeclare {
			names = append(names, definition.Name)
		}
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func (r *run) record(entry Entry) {
	if r.runner.transcript == nil {
		return
	}
	entry.At = r.runner.now()
	r.assignment.record(r.runner.transcript, r.log, entry)
}

func (a Assignment) record(transcript Transcript, log *logging.BoundLogger, entry Entry) {
	entry.Persona = a.Persona
	entry.Lens = a.Lens
	entry.Partition = a.Partition
	// A transcript is for whoever tunes the charters; a review never depends
	// on it, so a failure to write one is logged and the review goes on.
	if err := transcript.Record(entry); err != nil {
		log.Warn("transcript entry not written", logging.Error(err))
	}
}
