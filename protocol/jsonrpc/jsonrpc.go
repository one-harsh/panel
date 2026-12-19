// Package jsonrpc is JSON-RPC 2.0 over a pair of streams, one JSON object per
// line.
package jsonrpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const version = "2.0"

const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

// A line longer than this ends the stream, so a misbehaving peer cannot
// exhaust the reader's memory.
const maxLine = 64 << 20

type Call struct {
	ID     json.RawMessage
	Method string
	Params json.RawMessage
}

type Handler func(ctx context.Context, call *Call) (json.RawMessage, error)

type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string { return fmt.Sprintf("%s (%d)", e.Message, e.Code) }

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

var ErrLineTooLong = errors.New("jsonrpc: a line is longer than the stream allows")

func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(line)+len(chunk) > maxLine {
			return nil, ErrLineTooLong
		}
		line = append(line, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			return trimmed, nil
		}
		if err != nil {
			return nil, err
		}
		line = line[:0]
	}
}

// encoding/json escapes every newline inside a string, so one value is always
// one line.
func writeLine(w io.Writer, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = w.Write(append(encoded, '\n'))
	return err
}

// A handler's error that is not an Error is answered as an internal error, so
// nothing of it but the fact of failing reaches the caller. A request without
// an id is a notification, which JSON-RPC never answers.
func Serve(ctx context.Context, r io.Reader, w io.Writer, handler Handler) error {
	reader := bufio.NewReader(r)
	for {
		line, err := readLine(reader)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		answer := response{JSONRPC: version, ID: json.RawMessage("null")}
		var got request
		switch {
		case json.Unmarshal(line, &got) != nil:
			answer.Error = &Error{Code: CodeParseError, Message: "parse error"}
		case len(got.ID) == 0:
			continue
		case got.JSONRPC != version || got.Method == "":
			answer.ID, answer.Error = got.ID, &Error{Code: CodeInvalidRequest, Message: "invalid request"}
		default:
			answer.ID = got.ID
			answer.Result, err = handler(ctx, &Call{ID: got.ID, Method: got.Method, Params: got.Params})
			if err != nil && !errors.As(err, &answer.Error) {
				answer.Error = &Error{Code: CodeInternalError, Message: "internal error"}
			}
			if answer.Error == nil && answer.Result == nil {
				answer.Result = json.RawMessage("null")
			}
		}
		if answer.Error != nil {
			answer.Result = nil
		}
		if err := writeLine(w, answer); err != nil {
			return err
		}
	}
}
