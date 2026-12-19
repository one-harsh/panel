package jsonrpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadLine_OneObjectPerLine(t *testing.T) {
	reader := bufio.NewReaderSize(strings.NewReader("{\"a\":1}\r\n\n  \n{\"b\":"+strings.Repeat("2", 5000)+"}\n{\"c\":3}"), 16)

	first, err := readLine(reader)
	require.NoError(t, err)
	second, err := readLine(reader)
	require.NoError(t, err)
	last, err := readLine(reader)
	require.NoError(t, err)
	_, err = readLine(reader)

	assert.Equal(t, `{"a":1}`, string(first), "a carriage return is not part of the line")
	assert.Len(t, second, 5006, "a line longer than the buffer is read whole, and blank lines are skipped")
	assert.Equal(t, `{"c":3}`, string(last), "the last line needs no newline")
	assert.ErrorIs(t, err, io.EOF)
}

func TestReadLine_ALinePastTheBoundEndsTheStream(t *testing.T) {
	_, err := readLine(bufio.NewReader(strings.NewReader(strings.Repeat("x", maxLine+1) + "\n")))

	assert.ErrorIs(t, err, ErrLineTooLong)
}

func peer(t *testing.T, answer func(request map[string]any) string) (*Stream, func()) {
	t.Helper()
	toPeer, fromPanel := io.Pipe()
	toPanel, fromPeer := io.Pipe()
	go func() {
		reader := bufio.NewReader(toPeer)
		for {
			line, err := readLine(reader)
			if err != nil {
				return
			}
			var request map[string]any
			require.NoError(t, json.Unmarshal(line, &request))
			if reply := answer(request); reply != "" {
				_, _ = fromPeer.Write([]byte(reply + "\n"))
			}
		}
	}()
	return NewStream(toPanel, fromPanel), func() { _ = fromPeer.Close(); _ = fromPanel.Close() }
}

func TestStream_ACallGetsTheAnswerCarryingItsID(t *testing.T) {
	var asked map[string]any
	stream, done := peer(t, func(request map[string]any) string {
		asked = request
		return `{"jsonrpc":"2.0","id":7,"result":{"ok":true}}`
	})
	defer done()

	result, err := stream.RoundTrip(context.Background(), &Call{ID: json.RawMessage("7"), Method: "read_change", Params: json.RawMessage(`{}`)})

	require.NoError(t, err)
	assert.JSONEq(t, `{"ok":true}`, string(result))
	assert.Equal(t, map[string]any{"jsonrpc": "2.0", "id": 7.0, "method": "read_change", "params": map[string]any{}}, asked)
}

func TestStream_AnErrorAnswerIsTheCallsError(t *testing.T) {
	stream, done := peer(t, func(map[string]any) string {
		return `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"down","data":{"retryable":true}}}`
	})
	defer done()

	_, err := stream.RoundTrip(context.Background(), &Call{ID: json.RawMessage("1"), Method: "read_change"})

	var rpc *Error
	require.ErrorAs(t, err, &rpc)
	assert.Equal(t, -32000, rpc.Code)
	assert.JSONEq(t, `{"retryable":true}`, string(rpc.Data))
	assert.Equal(t, "down (-32000)", rpc.Error())
}

func TestStream_WhatBreaksTheStream(t *testing.T) {
	for name, tc := range map[string]struct {
		answer string
		want   string
	}{
		"an answer to what was not asked": {`{"jsonrpc":"2.0","id":99,"result":{}}`, "id 99, which was not asked"},
		"an answer that is not JSON":      {`not json`, "not JSON-RPC"},
		"an answer of another version":    {`{"jsonrpc":"1.0","id":1,"result":{}}`, "not JSON-RPC 2.0"},
		"an answer with no id":            {`{"jsonrpc":"2.0","result":{}}`, "carries no id"},
		"an answer with neither":          {`{"jsonrpc":"2.0","id":1}`, "exactly one of a result and an error"},
		"an answer with both":             {`{"jsonrpc":"2.0","id":1,"result":{},"error":{"code":1,"message":"x"}}`, "exactly one of a result and an error"},
	} {
		t.Run(name, func(t *testing.T) {
			stream, done := peer(t, func(map[string]any) string { return tc.answer })
			defer done()

			_, err := stream.RoundTrip(context.Background(), &Call{ID: json.RawMessage("1"), Method: "initialize"})
			_, again := stream.RoundTrip(context.Background(), &Call{ID: json.RawMessage("2"), Method: "read_change"})

			assert.ErrorIs(t, err, ErrBroken)
			assert.ErrorContains(t, err, tc.want)
			assert.ErrorIs(t, again, ErrBroken, "nothing more is asked of a broken stream")
		})
	}
}

func TestStream_OutputEndingFailsTheCallWaiting(t *testing.T) {
	stream, done := peer(t, func(map[string]any) string { return "" })
	go func() {
		time.Sleep(10 * time.Millisecond)
		done()
	}()

	_, err := stream.RoundTrip(context.Background(), &Call{ID: json.RawMessage("1"), Method: "publish"})

	assert.ErrorIs(t, err, ErrBroken)
}

func TestStream_ACallNotAnsweredInTimeEndsTheStream(t *testing.T) {
	stream, done := peer(t, func(map[string]any) string { return "" })
	defer done()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	_, err := stream.RoundTrip(ctx, &Call{ID: json.RawMessage("1"), Method: "publish"})
	_, again := stream.RoundTrip(context.Background(), &Call{ID: json.RawMessage("2"), Method: "publish"})

	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorIs(t, err, ErrBroken)
	assert.ErrorIs(t, again, ErrBroken, "a late answer would answer what is no longer asked")
}

func TestStream_ACallTheOtherSideDoesNotReadEndsTheStreamInTime(t *testing.T) {
	fromPeer, _ := io.Pipe()
	_, toPeer := io.Pipe()
	defer func() { _ = fromPeer.Close(); _ = toPeer.Close() }()
	stream := NewStream(fromPeer, toPeer)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	_, err := stream.RoundTrip(ctx, &Call{ID: json.RawMessage("1"), Method: "publish"})

	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorIs(t, err, ErrBroken)
}

func TestStream_ClosingEndsTheOtherSidesInput(t *testing.T) {
	toPeer, fromPanel := io.Pipe()
	fromPeer, _ := io.Pipe()
	defer func() { _ = fromPeer.Close() }()
	stream := NewStream(fromPeer, fromPanel)

	require.NoError(t, stream.Close(context.Background()))
	_, read := toPeer.Read(make([]byte, 1))
	_, err := stream.RoundTrip(context.Background(), &Call{ID: json.RawMessage("1"), Method: "publish"})

	assert.ErrorIs(t, read, io.EOF)
	assert.ErrorIs(t, err, ErrBroken, "nothing more is asked once the session is over")
}

func TestStream_ClosingFailsTheCallWaiting(t *testing.T) {
	stream, done := peer(t, func(map[string]any) string { return "" })
	defer done()
	failed := make(chan error, 1)
	go func() {
		_, err := stream.RoundTrip(context.Background(), &Call{ID: json.RawMessage("1"), Method: "publish"})
		failed <- err
	}()
	time.Sleep(10 * time.Millisecond)

	require.NoError(t, stream.Close(context.Background()))

	select {
	case err := <-failed:
		assert.ErrorIs(t, err, ErrBroken)
	case <-time.After(time.Second):
		t.Fatal("the call waiting was not failed when the session closed")
	}
}

func serve(t *testing.T, input string, handler Handler) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, Serve(context.Background(), strings.NewReader(input), &out, handler))
	var answers []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var answer map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &answer))
		answers = append(answers, answer)
	}
	return answers
}

func TestServe_AnswersEachRequestInOrder(t *testing.T) {
	answers := serve(t, `{"jsonrpc":"2.0","id":1,"method":"a","params":{"x":1}}`+"\n"+`{"jsonrpc":"2.0","id":"two","method":"b"}`+"\n",
		func(_ context.Context, call *Call) (json.RawMessage, error) {
			if call.Method == "b" {
				return nil, nil
			}
			return call.Params, nil
		})

	assert.Equal(t, []map[string]any{
		{"jsonrpc": "2.0", "id": 1.0, "result": map[string]any{"x": 1.0}},
		{"jsonrpc": "2.0", "id": "two", "result": nil},
	}, answers)
}

func TestServe_WhatItRefuses(t *testing.T) {
	never := func(context.Context, *Call) (json.RawMessage, error) {
		t.Error("the handler is not reached")
		return nil, nil
	}

	answers := serve(t, "not json\n"+`{"jsonrpc":"1.0","id":3,"method":"a"}`+"\n"+`{"jsonrpc":"2.0","id":4}`+"\n"+`{"jsonrpc":"2.0","method":"note"}`+"\n", never)

	require.Len(t, answers, 3, "a notification is never answered")
	assert.Equal(t, map[string]any{"code": -32700.0, "message": "parse error"}, answers[0]["error"])
	assert.Nil(t, answers[0]["id"])
	assert.Equal(t, map[string]any{"code": -32600.0, "message": "invalid request"}, answers[1]["error"])
	assert.Equal(t, 3.0, answers[1]["id"])
	assert.Equal(t, -32600.0, answers[2]["error"].(map[string]any)["code"])
}

func TestServe_AHandlersOwnErrorIsAnsweredButNoOtherDetail(t *testing.T) {
	answers := serve(t, `{"jsonrpc":"2.0","id":1,"method":"rpc"}`+"\n"+`{"jsonrpc":"2.0","id":2,"method":"other"}`+"\n",
		func(_ context.Context, call *Call) (json.RawMessage, error) {
			if call.Method == "rpc" {
				return nil, &Error{Code: -32004, Message: "could not publish", Data: json.RawMessage(`{"published":false}`)}
			}
			return nil, errors.New("token abc123 rejected")
		})

	assert.Equal(t, map[string]any{"code": -32004.0, "message": "could not publish", "data": map[string]any{"published": false}}, answers[0]["error"])
	assert.Equal(t, map[string]any{"code": -32603.0, "message": "internal error"}, answers[1]["error"])
}
