package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/one-harsh/panel/internal/companion"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/protocol/jsonrpc"
)

type server struct {
	// Starting Codex on the first request lets Panel receive a start failure
	// through the same protocol as other failures.
	open    func() (io.Writer, io.Reader, error)
	started bool
	app     appServerClient
}

// Every failure is answered with its reason: jsonrpc.Serve hides any error but
// its own.
func (s *server) handle(_ context.Context, request *jsonrpc.Call) (json.RawMessage, error) {
	answer, err := s.answer(request)
	if err != nil {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: err.Error()}
	}
	return answer, nil
}

func (s *server) answer(request *jsonrpc.Call) (json.RawMessage, error) {
	switch {
	case request.Method == "start" && !s.started:
		var a companion.Assignment
		if err := json.Unmarshal(request.Params, &a); err != nil {
			return nil, err
		}
		s.started = true
		in, out, err := s.open()
		if err != nil {
			return nil, fmt.Errorf("starting Codex: %w", err)
		}
		s.app = appServerClient{send: json.NewEncoder(in), receive: json.NewDecoder(out), transcript: a.Transcript}
		instructions := developerInstructions(a)
		if err := s.app.start(a, instructions); err != nil {
			return nil, err
		}
		if a.Transcript {
			return json.Marshal(companion.Event{Instructions: instructions})
		}
	case request.Method == "next" && s.started:
		if s.app.pending != nil {
			var answer inference.ToolResult
			if err := json.Unmarshal(request.Params, &answer); err != nil {
				return nil, errors.New("expected the pending tool result")
			}
			if err := s.app.reply(answer); err != nil {
				return nil, err
			}
		}
	default:
		return nil, errors.New("unexpected companion request")
	}
	event, err := s.app.next()
	if err != nil {
		return nil, err
	}
	return json.Marshal(event)
}
