package convener

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/persona"
)

func started(t *testing.T, p *pool) *seat {
	t.Helper()
	s, err := p.start(t.Context())
	require.NoError(t, err)
	return s
}

// A start that must wait for a slot runs on its own, and is queued once the
// pool has counted it.
func startLater(t *testing.T, p *pool) <-chan *seat {
	t.Helper()
	p.mu.Lock()
	queued := len(p.starting)
	p.mu.Unlock()
	out := make(chan *seat, 1)
	go func() {
		s, err := p.start(t.Context())
		if err == nil {
			out <- s
		}
	}()
	require.Eventually(t, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.starting) == queued+1
	}, 5*time.Second, time.Millisecond)
	return out
}

func given(t *testing.T, answer <-chan persona.Grant) persona.Grant {
	t.Helper()
	select {
	case grant, ok := <-answer:
		require.True(t, ok, "a grant, not that none will come")
		return grant
	default:
		require.Fail(t, "no answer yet")
		return persona.Grant{}
	}
}

func unanswered(t *testing.T, answer <-chan persona.Grant) {
	t.Helper()
	select {
	case grant, ok := <-answer:
		require.Failf(t, "answered", "grant %v, open %v", grant, ok)
	default:
	}
}

func TestPool_WhatIsReturnedIsSplitEquallyAmongTheLensesWaiting(t *testing.T) {
	p := newPool(maxAtOnce, 3)
	a, b, c := started(t, p), started(t, p), started(t, p)
	first, second := a.Wait(t.Context()), b.Wait(t.Context())

	c.Return(20_001)

	assert.Equal(t, persona.Grant{Tokens: 10_000}, given(t, first))
	assert.Equal(t, persona.Grant{Tokens: 10_000}, given(t, second))
	assert.Equal(t, 1, p.tokens, "what does not split evenly stays for the next")
}

func TestPool_AReturnTooSmallToSplitGoesWholeToTheLensWaitingLongest(t *testing.T) {
	p := newPool(maxAtOnce, 3)
	a, b, c := started(t, p), started(t, p), started(t, p)
	first, second := a.Wait(t.Context()), b.Wait(t.Context())

	c.Return(2*minGrant - 1)

	assert.Equal(t, persona.Grant{Tokens: 2*minGrant - 1}, given(t, first))
	unanswered(t, second)
}

func TestPool_TheWaitingAreToldNoneWillComeOnlyOnceNoLensRunsOrIsLeftToStart(t *testing.T) {
	p := newPool(maxAtOnce, 3)
	a, b := started(t, p), started(t, p)
	waiting := a.Wait(t.Context())

	b.done()
	unanswered(t, waiting)
	c := started(t, p)
	c.done()

	_, open := <-waiting
	assert.False(t, open)
}

func TestPool_AWaitingLensGivesUpItsSlot(t *testing.T) {
	p := newPool(1, 2)
	a := started(t, p)
	next := startLater(t, p)

	a.Wait(t.Context())

	require.Eventually(t, func() bool { return len(next) == 1 }, 5*time.Second, time.Millisecond)
}

func TestPool_ALensGrantedMoreGetsASlotBackAheadOfLensesNotYetStarted(t *testing.T) {
	p := newPool(1, 3)
	a := started(t, p)
	second := startLater(t, p)
	third := startLater(t, p)
	waiting := a.Wait(t.Context())
	var b *seat
	require.Eventually(t, func() bool {
		select {
		case b = <-second:
			return true
		default:
			return false
		}
	}, 5*time.Second, time.Millisecond)

	b.Return(minGrant)
	unanswered(t, waiting)
	b.done()

	assert.Equal(t, persona.Grant{Tokens: minGrant}, given(t, waiting))
	assert.Empty(t, third, "the lens not yet started waits for the next slot")
	p.mu.Lock()
	assert.Len(t, p.starting, 1)
	p.mu.Unlock()
}

// A lens that stopped waiting on its own, at the review's deadline, never
// takes what it was granted.
func TestPool_AGrantALensNeverTookGoesBack(t *testing.T) {
	for name, slots := range map[string]int{
		"handed over":          maxAtOnce,
		"still waiting a slot": 1,
	} {
		t.Run(name, func(t *testing.T) {
			p := newPool(slots, 2)
			a := started(t, p)
			var b *seat
			if slots == 1 {
				next := startLater(t, p)
				a.Wait(t.Context())
				require.Eventually(t, func() bool {
					select {
					case b = <-next:
						return true
					default:
						return false
					}
				}, 5*time.Second, time.Millisecond)
			} else {
				b = started(t, p)
				a.Wait(t.Context())
			}

			b.Return(minGrant)
			a.done()

			assert.Equal(t, minGrant, p.tokens)
		})
	}
}
