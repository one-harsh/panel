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
	announced int
	// The point where others start waiting is told once, apart from the
	// bands, so a token notice sent before it never swallows it.
	toldAwaited bool
}

func newAllowance(budget Budget, started time.Time) *allowance {
	return &allowance{budget: budget, started: started}
}

func (a *allowance) charge(usage inference.Usage) {
	a.charged += usage.InputTokens + usage.CacheWriteTokens + usage.OutputTokens
}

// The review's deadline is the operator's, so running out of time is its
// own shortfall rather than one of this persona's budget.
const ranOutOfTime = "the review ran out of time"

func (a *allowance) spent(now time.Time) (what, shortfall string) {
	switch {
	case a.charged >= a.budget.Tokens:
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

// A persona is told where it stands each time whichever of tokens or time is
// scarcer passes another halving of what was left: past a half,
// three quarters and seven eighths. That is a few times per persona, more
// often near the end. Its time runs from its own start to the review's
// deadline, so a lens started late is told sooner. A persona others wait on
// counts its time from the point they start waiting, is told once when it
// reaches that point, and then at each halving of what is left after it.
// Empty when no notice is due.
func (a *allowance) notice(now time.Time, declares string) string {
	tokensLeft := a.budget.Tokens - a.charged
	timed := !a.budget.Until.IsZero()
	span, timeLeft := a.budget.Until.Sub(a.started), a.budget.Until.Sub(now)
	awaited := !a.budget.Awaited.IsZero()
	if awaited {
		// Waited on, a persona's time is counted from when the others start
		// losing theirs, so it hears first at that point and then at each
		// halving of what is left after it.
		span = a.budget.Until.Sub(a.budget.Awaited)
	}
	band := 0
	for share := 2; band < 3; share *= 2 {
		if tokensLeft*share > a.budget.Tokens && !a.timeBand(now, share, span, timeLeft) {
			break
		}
		band++
	}
	crossed := awaited && !a.toldAwaited && !now.Before(a.budget.Awaited)
	if band <= a.announced && !crossed {
		return ""
	}
	a.announced = max(a.announced, band)
	if crossed {
		a.toldAwaited = true
	}
	if awaited {
		return a.awaitedNotice(now, tokensLeft, declares)
	}
	if !timed {
		return fmt.Sprintf("Budget: about %d tokens remain. When they run out, nothing but %s will run, "+
			"so plan what is left of your work and declare as you go.", tokensLeft, declares)
	}
	return fmt.Sprintf("Budget: about %d tokens and %s remain. When either runs out, nothing but %s will run, "+
		"so plan what is left of your work and declare as you go.", tokensLeft, minutes(timeLeft), declares)
}

// Whether time alone puts the persona in the band whose share is given: for
// a persona waited on, the first band is reaching the point where others
// wait, and each later one a halving of what is left after it.
func (a *allowance) timeBand(now time.Time, share int, span, timeLeft time.Duration) bool {
	switch {
	case a.budget.Until.IsZero():
		return false
	case a.budget.Awaited.IsZero():
		return timeLeft*time.Duration(share) <= span
	case now.Before(a.budget.Awaited):
		return false
	}
	return timeLeft*time.Duration(share/2) <= span
}

// The minutes left to the review's deadline are the others' too, so a
// persona waited on is never told them as its own.
func (a *allowance) awaitedNotice(now time.Time, tokensLeft int, declares string) string {
	if now.Before(a.budget.Awaited) {
		return fmt.Sprintf("Budget: about %d tokens and %s of your share of the time remain; others examining this change "+
			"start only once you declare. When the tokens run out, nothing but %s will run, "+
			"so plan what is left of your work and declare as you go.", tokensLeft, minutes(a.budget.Awaited.Sub(now)), declares)
	}
	return fmt.Sprintf("Budget: about %d tokens remain, and your share of the time is spent: others examining this change "+
		"start only once you declare, so every minute you take now is one less for them. Declare as soon as you can; "+
		"when the tokens or the review's time run out, nothing but %s will run.", tokensLeft, declares)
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
