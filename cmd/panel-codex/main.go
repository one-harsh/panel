package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"strings"

	"github.com/one-harsh/panel/internal/companion"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/protocol/jsonrpc"
)

func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	cmd := exec.CommandContext(ctx, "codex", "app-server", "--forced-login-method", "chatgpt")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()
	s := server{send: json.NewEncoder(stdin), receive: json.NewDecoder(stdout)}
	return jsonrpc.Serve(ctx, os.Stdin, os.Stdout, s.handle)
}

type server struct {
	send    *json.Encoder
	receive *json.Decoder
	started bool
	pending json.RawMessage
	callID  string
}

func (s *server) handle(_ context.Context, request *jsonrpc.Call) (json.RawMessage, error) {
	switch {
	case request.Method == "start" && !s.started:
		var a companion.Assignment
		if err := json.Unmarshal(request.Params, &a); err != nil {
			return nil, err
		}
		s.started = true
		if err := s.start(a); err != nil {
			return nil, err
		}
	case request.Method == "next" && s.started:
		if s.pending != nil {
			var answer inference.ToolResult
			if err := json.Unmarshal(request.Params, &answer); err != nil || answer.CallID != s.callID {
				return nil, errors.New("expected the pending tool result")
			}
			if err := s.send.Encode(map[string]any{"id": s.pending, "result": map[string]any{
				"success": !answer.IsError, "contentItems": []map[string]string{{"type": "inputText", "text": answer.Content}},
			}}); err != nil {
				return nil, err
			}
			s.pending = nil
		}
	default:
		return nil, errors.New("unexpected companion request")
	}
	event, err := s.next()
	if err != nil {
		return nil, err
	}
	return json.Marshal(event)
}

type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

func (s *server) read() (message, error) {
	var m message
	if err := s.receive.Decode(&m); err != nil {
		return m, err
	}
	if m.Error != nil {
		return m, errors.New("the app server rejected the request")
	}
	return m, nil
}

func (s *server) request(id, method string, params any) (json.RawMessage, error) {
	data, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	if err := s.send.Encode(message{ID: json.RawMessage(id), Method: method, Params: data}); err != nil {
		return nil, err
	}
	for {
		m, err := s.read()
		if err != nil {
			return nil, err
		}
		if m.ID == nil {
			continue
		}
		if string(m.ID) != id || m.Method != "" {
			return nil, errors.New("unexpected App Server reply")
		}
		return m.Result, nil
	}
}

func (s *server) start(a companion.Assignment) error {
	if _, err := s.request("1", "initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "panel", "version": "0"},
		"capabilities": map[string]bool{"experimentalApi": true},
	}); err != nil {
		return err
	}
	if err := s.send.Encode(message{Method: "initialized"}); err != nil {
		return err
	}
	var offered []map[string]any
	for _, tool := range a.Tools {
		offered = append(offered, map[string]any{"type": "function", "name": tool.Name, "description": tool.Description, "inputSchema": tool.InputSchema})
	}
	raw, err := s.request("2", "thread/start", map[string]any{
		"model": a.Model, "ephemeral": true, "isolatedDynamicTools": true, "environments": []string{},
		"approvalPolicy": "never", "dynamicTools": offered, "baseInstructions": a.Charter,
		"developerInstructions": "Use only the tools provided for this assignment.",
	})
	if err != nil {
		return err
	}
	var started struct {
		Thread struct{ ID string }
		Model  string
	}
	if err := json.Unmarshal(raw, &started); err != nil {
		return err
	}
	if started.Thread.ID == "" || started.Model != a.Model {
		return errors.New("the app server did not start the requested thread")
	}
	var input strings.Builder
	for _, segment := range a.Opening {
		input.WriteString(segment.Text)
	}
	input.WriteString("\n" + a.Task)
	turn := map[string]any{"threadId": started.Thread.ID, "input": []map[string]string{{"type": "text", "text": input.String()}}}
	if a.Effort != "" {
		turn["effort"] = a.Effort
	}
	data, err := json.Marshal(turn)
	if err != nil {
		return err
	}
	return s.send.Encode(message{ID: json.RawMessage("3"), Method: "turn/start", Params: data})
}

func (s *server) next() (companion.Event, error) {
	for {
		m, err := s.read()
		if err != nil {
			return companion.Event{}, err
		}
		switch m.Method {
		case "":
			if string(m.ID) != "3" {
				return companion.Event{}, errors.New("unexpected turn reply")
			}
		case "item/tool/call":
			var call struct {
				CallID, Tool string
				Arguments    json.RawMessage
			}
			if err := json.Unmarshal(m.Params, &call); err != nil {
				return companion.Event{}, err
			}
			if m.ID == nil || call.CallID == "" {
				return companion.Event{}, errors.New("tool call without an id")
			}
			s.pending, s.callID = m.ID, call.CallID
			return companion.Event{Call: &inference.ToolCall{ID: call.CallID, Name: call.Tool, Input: call.Arguments}}, nil
		case "thread/tokenUsage/updated":
			var update struct {
				TokenUsage struct {
					Total struct{ InputTokens, CachedInputTokens, OutputTokens int }
				}
			}
			if err := json.Unmarshal(m.Params, &update); err != nil {
				return companion.Event{}, err
			}
			total := update.TokenUsage.Total
			return companion.Event{Usage: &inference.Usage{
				InputTokens:  total.InputTokens - total.CachedInputTokens,
				CachedTokens: total.CachedInputTokens, OutputTokens: total.OutputTokens,
			}}, nil
		case "turn/completed":
			var completed struct{ Turn struct{ Status string } }
			if err := json.Unmarshal(m.Params, &completed); err != nil {
				return companion.Event{}, err
			}
			if completed.Turn.Status != "completed" {
				return companion.Event{}, errors.New("the turn did not complete")
			}
			return companion.Event{End: true}, nil
		default:
			if m.ID != nil {
				return companion.Event{}, errors.New("unexpected App Server request")
			}
		}
	}
}
