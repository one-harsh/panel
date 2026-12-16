package persona

import (
	"fmt"
	"time"

	"github.com/one-harsh/panel/internal/inference"
)

// What a persona may still spend examining, and when it is told where it
// stands. Closing turns are charged to the persona's usage, never here.
type allowance struct {
	budget    Budget
	started   time.Time
	charged   int
	examining int
	announced int
}

func newAllowance(budget Budget, started time.Time) *allowance {
	return &allowance{budget: budget, started: started}
}

func (a *allowance) charge(usage inference.Usage) {
	a.charged += usage.InputTokens + usage.CacheWriteTokens + usage.OutputTokens
	a.examining++
}

// The review's deadline is the operator's, so running out of time is its
// own shortfall rather than one of this persona's budget.
const ranOutOfTime = "the review ran out of time"

func (a *allowance) spent(now time.Time) (what, shortfall string) {
	switch {
	case a.charged >= a.budget.Tokens || a.examining >= a.budget.Turns:
		return "budget", "its budget ran out before it finished"
	case a.outOfTime(now):
		return "time", ranOutOfTime
	}
	return "", ""
}

func (a *allowance) outOfTime(now time.Time) bool {
	return !a.budget.Until.IsZero() && !now.Before(a.budget.Until)
}

func (a *allowance) left() int {
	return a.budget.Tokens - a.charged
}

// A persona is told where it stands each time whichever of tokens, turns or
// time is scarcest passes another halving of what was left: past a half,
// three quarters and seven eighths. That is a few times per persona, more
// often near the end. Its time runs from its own start to the review's
// deadline, so a lens started late is told sooner. Empty when no notice is
// due.
func (a *allowance) notice(now time.Time, declares string) string {
	tokensLeft, turnsLeft := a.budget.Tokens-a.charged, a.budget.Turns-a.examining
	timed := !a.budget.Until.IsZero()
	span, timeLeft := a.budget.Until.Sub(a.started), a.budget.Until.Sub(now)
	band := 0
	for share := 2; band < 3; share *= 2 {
		if tokensLeft*share > a.budget.Tokens && turnsLeft*share > a.budget.Turns && (!timed || timeLeft*time.Duration(share) > span) {
			break
		}
		band++
	}
	if band <= a.announced {
		return ""
	}
	a.announced = band
	if !timed {
		return fmt.Sprintf("Budget: about %d tokens and %d turns remain. When either runs out, nothing but %s will run, "+
			"so plan what is left of your work and declare as you go.", tokensLeft, turnsLeft, declares)
	}
	return fmt.Sprintf("Budget: about %d tokens, %d turns and %s remain. When any runs out, nothing but %s will run, "+
		"so plan what is left of your work and declare as you go.", tokensLeft, turnsLeft, minutes(timeLeft), declares)
}

func minutes(left time.Duration) string {
	switch whole := int(left / time.Minute); {
	case whole < 1:
		return "less than a minute"
	case whole == 1:
		return "1 minute"
	default:
		return fmt.Sprintf("%d minutes", whole)
	}
}
