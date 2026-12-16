package convener

import (
	"context"
	"sync"

	"github.com/one-harsh/panel/internal/persona"
)

// Below this, a share of what was returned buys too little to examine with,
// so the lens longest in the queue takes the whole return instead.
const minGrant = 5_000

// Only what shares held is ever granted, so a review's budget still scales
// with its change.
type pool struct {
	mu               sync.Mutex
	tokens           int
	free             int
	pending, running int
	waiting          []*seat
	answered         []*seat
	starting         []chan struct{}
}

func newPool(slots, lenses int) *pool {
	return &pool{free: slots, pending: lenses}
}

type seat struct {
	pool   *pool
	holds  bool
	answer chan persona.Grant
	// Granted, but not yet handed over, for want of a slot.
	grant   persona.Grant
	granted bool
}

func (p *pool) start(ctx context.Context) (*seat, error) {
	p.mu.Lock()
	if p.free > 0 && len(p.answered) == 0 && len(p.starting) == 0 {
		p.free--
		p.pending--
		p.running++
		p.mu.Unlock()
		return &seat{pool: p, holds: true}, nil
	}
	started := make(chan struct{})
	p.starting = append(p.starting, started)
	p.mu.Unlock()

	select {
	case <-started:
		return &seat{pool: p, holds: true}, nil
	case <-ctx.Done():
		p.mu.Lock()
		defer p.mu.Unlock()
		if i := indexOf(p.starting, started); i >= 0 {
			p.starting = append(p.starting[:i], p.starting[i+1:]...)
			p.pending--
		} else {
			p.free++
			p.running--
		}
		p.dispatch()
		return nil, ctx.Err()
	}
}

func (s *seat) Wait(context.Context) <-chan persona.Grant {
	p := s.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	s.release()
	s.answer = make(chan persona.Grant, 1)
	s.granted = false
	p.waiting = append(p.waiting, s)
	p.dispatch()
	return s.answer
}

func (s *seat) Return(tokens int) {
	p := s.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokens += tokens
	p.dispatch()
}

// A lens that ended may have left the queue on its own, at the review's
// deadline, so whatever it was granted and never took goes back.
func (s *seat) done() {
	p := s.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	p.waiting = remove(p.waiting, s)
	if i := indexOf(p.answered, s); i >= 0 {
		p.answered = append(p.answered[:i], p.answered[i+1:]...)
		if s.granted {
			p.tokens += s.grant.Tokens
		}
	}
	if s.answer != nil {
		select {
		case grant, ok := <-s.answer:
			if ok {
				p.tokens += grant.Tokens
			}
		default:
		}
	}
	s.release()
	p.dispatch()
}

func (s *seat) release() {
	if s.holds {
		s.holds = false
		s.pool.free++
		s.pool.running--
	}
}

func (p *pool) dispatch() {
	if n := len(p.waiting); n > 0 && p.tokens > 0 {
		if share := p.tokens / n; share >= minGrant {
			for _, s := range p.waiting {
				s.grant, s.granted = persona.Grant{Tokens: share}, true
			}
			p.tokens -= share * n
			p.answered = append(p.answered, p.waiting...)
			p.waiting = nil
		} else {
			head := p.waiting[0]
			head.grant, head.granted = persona.Grant{Tokens: p.tokens}, true
			p.tokens = 0
			p.answered = append(p.answered, head)
			p.waiting = p.waiting[1:]
		}
	}
	// Nothing more can be returned once no lens runs or is left to start.
	if len(p.waiting) > 0 && p.pending == 0 && p.running == 0 && len(p.answered) == 0 {
		p.answered = append(p.answered, p.waiting...)
		p.waiting = nil
	}
	for p.free > 0 && len(p.answered) > 0 {
		s := p.answered[0]
		p.answered = p.answered[1:]
		p.free--
		p.running++
		s.holds = true
		if s.granted {
			s.granted = false
			s.answer <- s.grant
		} else {
			close(s.answer)
		}
	}
	for p.free > 0 && len(p.answered) == 0 && len(p.starting) > 0 {
		started := p.starting[0]
		p.starting = p.starting[1:]
		p.free--
		p.pending--
		p.running++
		close(started)
	}
}

func indexOf[T comparable](all []T, one T) int {
	for i, each := range all {
		if each == one {
			return i
		}
	}
	return -1
}

func remove[T comparable](all []T, one T) []T {
	if i := indexOf(all, one); i >= 0 {
		return append(all[:i], all[i+1:]...)
	}
	return all
}
