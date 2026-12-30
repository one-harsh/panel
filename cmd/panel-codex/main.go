package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
		fmt.Fprintln(os.Stderr, "panel-codex:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	cmd := exec.CommandContext(ctx, "codex", "app-server", "--forced-login-method", "chatgpt")
	defer func() {
		cancel()
		if cmd.Process != nil {
			_ = cmd.Wait()
		}
	}()
	s := server{open: func() (io.Writer, io.Reader, error) {
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return nil, nil, err
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return nil, nil, err
		}
		return stdin, stdout, cmd.Start()
	}}
	return jsonrpc.Serve(ctx, os.Stdin, os.Stdout, s.handle)
}

type server struct {
	// Codex is started by the first request, so that a failure to start it is
	// answered like any other.
	open    func() (io.Writer, io.Reader, error)
	send    *json.Encoder
	receive *json.Decoder
	started bool
	pending json.RawMessage
	callID  string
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
	Error  *failure        `json:"error,omitempty"`
}

type failure struct {
	Message string `json:"message"`
}

func (f *failure) Error() string { return "Codex: " + f.Message }

func (s *server) read() (message, error) {
	var m message
	if err := s.receive.Decode(&m); err != nil {
		return m, fmt.Errorf("the App Server stopped: %w", err)
	}
	if m.Error != nil {
		return m, m.Error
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

const specialistAddendum = `

Before marking a finding blocking, show how a supported operation or accepted input leads to the failure. Identify the consequence for the people or systems that rely on the behavior, and explain why it warrants holding up this change.

Use the project's documented guarantees, callers, and operating conditions to check your assumptions. Weigh both the likelihood and the consequence. A rare failure can still be blocking.

Apply the blocking criteria for your lens. If the behavior matches the documented design, explain what would still make it a defect. Leave it out if the evidence shows no problem.`

func (s *server) start(a companion.Assignment) error {
	in, out, err := s.open()
	if err != nil {
		return fmt.Errorf("starting Codex: %w", err)
	}
	s.send, s.receive = json.NewEncoder(in), json.NewDecoder(out)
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
	instructions := "Use only the tools provided for this assignment."
	if a.Persona == "specialist" {
		instructions += specialistAddendum
	}
	// HLD-Deviation (shared openings): each Specialist starts a fresh thread,
	// so waiting for the first answer doesn't warm the others' preamble cache.
	// TODO: Share the preamble across Specialists once App Server supports
	// forking a common thread with isolated dynamic tools.
	// https://github.com/openai/codex/issues/21796
	raw, err := s.request("2", "thread/start", map[string]any{
		"model": a.Model, "ephemeral": true, "isolatedDynamicTools": true, "environments": []string{},
		"approvalPolicy": "never", "dynamicTools": offered, "baseInstructions": a.Charter,
		"developerInstructions": instructions,
	})
	if err != nil {
		return err
	}
	var started struct {
		Thread               struct{ ID string }
		Model                string
		IsolatedDynamicTools bool
	}
	if err := json.Unmarshal(raw, &started); err != nil {
		return err
	}
	if started.Thread.ID == "" {
		return errors.New("the App Server started no thread")
	}
	if started.Model != a.Model {
		return fmt.Errorf("the App Server started %q, not %q", started.Model, a.Model)
	}
	// What Panel reads is data: a Codex too old to know the setting ignores it,
	// and the persona would then follow instructions and use tools of its own.
	if !started.IsolatedDynamicTools {
		return errors.New("this version of Codex cannot keep its own instructions and tools out of a review; update it")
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
			// Codex can hold this update until the tool result is sent.
			// Waiting for it before replying would stall both sides.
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
			var completed struct {
				Turn struct {
					Status string
					Error  *failure
				}
			}
			if err := json.Unmarshal(m.Params, &completed); err != nil {
				return companion.Event{}, err
			}
			if completed.Turn.Error != nil {
				return companion.Event{}, completed.Turn.Error
			}
			if completed.Turn.Status != "completed" {
				return companion.Event{}, fmt.Errorf("the App Server ended the turn as %q", completed.Turn.Status)
			}
			return companion.Event{End: true}, nil
		default:
			if m.ID != nil {
				return companion.Event{}, errors.New("unexpected App Server request")
			}
		}
	}
}
