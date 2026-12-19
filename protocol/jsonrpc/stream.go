package jsonrpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

var ErrBroken = errors.New("jsonrpc: the stream is broken")

type Stream struct {
	writing sync.Mutex
	w       io.WriteCloser

	mu      sync.Mutex
	waiting map[string]chan response
	broken  error
}

func NewStream(r io.Reader, w io.WriteCloser) *Stream {
	s := &Stream{w: w, waiting: map[string]chan response{}}
	go s.read(bufio.NewReader(r))
	return s
}

func (s *Stream) RoundTrip(ctx context.Context, call *Call) (json.RawMessage, error) {
	answer := make(chan response, 1)
	id := string(call.ID)
	s.mu.Lock()
	if s.broken != nil {
		s.mu.Unlock()
		return nil, s.broken
	}
	s.waiting[id] = answer
	s.mu.Unlock()

	// A call is bounded by its deadline even while the other side stops
	// reading, so the write is waited on beside it.
	written := make(chan error, 1)
	go func() {
		s.writing.Lock()
		defer s.writing.Unlock()
		written <- writeLine(s.w, request{JSONRPC: version, ID: call.ID, Method: call.Method, Params: call.Params})
	}()
	select {
	case err := <-written:
		if err != nil {
			s.fail(fmt.Errorf("%w: writing %s: %w", ErrBroken, call.Method, err))
			return nil, s.brokenErr()
		}
	case <-ctx.Done():
		s.fail(fmt.Errorf("%w: %s was not sent in time: %w", ErrBroken, call.Method, ctx.Err()))
		return nil, s.brokenErr()
	}

	select {
	case got, ok := <-answer:
		if !ok {
			return nil, s.brokenErr()
		}
		if got.Error != nil {
			return nil, got.Error
		}
		return got.Result, nil
	case <-ctx.Done():
		// A late answer would be an answer to what is no longer asked, so a
		// call not answered in time ends the stream.
		s.fail(fmt.Errorf("%w: %s was not answered: %w", ErrBroken, call.Method, ctx.Err()))
		return nil, s.brokenErr()
	}
}

// A call still waiting when the session closes would wait out its deadline
// for an answer that cannot come, so closing fails the stream first.
func (s *Stream) Close(context.Context) error {
	s.fail(fmt.Errorf("%w: the session was closed", ErrBroken))
	return s.w.Close()
}

func (s *Stream) brokenErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.broken
}

func (s *Stream) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.broken != nil {
		return
	}
	s.broken = err
	for id, answer := range s.waiting {
		close(answer)
		delete(s.waiting, id)
	}
}

func (s *Stream) read(r *bufio.Reader) {
	for {
		line, err := readLine(r)
		if errors.Is(err, io.EOF) {
			s.fail(fmt.Errorf("%w: the other side's output ended", ErrBroken))
			return
		}
		if err != nil {
			s.fail(fmt.Errorf("%w: %w", ErrBroken, err))
			return
		}
		var got response
		if err := json.Unmarshal(line, &got); err != nil {
			s.fail(fmt.Errorf("%w: an answer is not JSON-RPC: %w", ErrBroken, err))
			return
		}
		if problem := malformed(got); problem != "" {
			s.fail(fmt.Errorf("%w: %s", ErrBroken, problem))
			return
		}
		s.mu.Lock()
		answer, asked := s.waiting[string(got.ID)]
		delete(s.waiting, string(got.ID))
		s.mu.Unlock()
		if !asked {
			s.fail(fmt.Errorf("%w: an answer carries id %s, which was not asked", ErrBroken, got.ID))
			return
		}
		answer <- got
	}
}

func malformed(got response) string {
	switch {
	case got.JSONRPC != version:
		return fmt.Sprintf("an answer is not JSON-RPC %s", version)
	case len(got.ID) == 0:
		return "an answer carries no id"
	case (got.Error == nil) == (got.Result == nil):
		return "an answer must carry exactly one of a result and an error"
	}
	return ""
}
