// Package server is the answering side of a version 1 session: an adapter's
// side.
package server

import (
	"context"
	"encoding/json"
	"io"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/internal/session"
)

type Adapter interface {
	Initialize(ctx context.Context, params surfacev1.InitializeParams) (surfacev1.InitializeResult, error)
	ReadChange(ctx context.Context) (surfacev1.ReadChangeResult, error)
	StillStands(ctx context.Context, params surfacev1.StillStandsParams) (surfacev1.StillStandsResult, error)
	Publish(ctx context.Context, params surfacev1.PublishParams) (surfacev1.PublishResult, error)
}

// Required of an adapter that declares the record capability.
type RecordKeeper interface {
	ReadRecord(ctx context.Context) (surfacev1.ReadRecordResult, error)
}

// Required of an adapter that declares the previous_review capability.
type ThreadKeeper interface {
	ReadPrevious(ctx context.Context) (surfacev1.ReadPreviousResult, error)
}

// Required of an adapter that declares the acknowledge capability.
type Acknowledger interface {
	Acknowledge(ctx context.Context, params surfacev1.AcknowledgeParams) error
}

// Required of an adapter that declares the conversation capability.
type Converser interface {
	ReadMessage(ctx context.Context, params surfacev1.ReadMessageParams) (surfacev1.ReadMessageResult, error)
	Answer(ctx context.Context, params surfacev1.AnswerParams) error
}

func Serve(ctx context.Context, r io.Reader, w io.Writer, adapter Adapter) error {
	s, err := session.New(session.Answering)
	if err != nil {
		return err
	}
	return jsonrpc.Serve(ctx, r, w, func(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
		params, err := s.Params(call.Method, call.Params)
		if err != nil {
			return nil, err
		}
		result, err := dispatch(ctx, adapter, call.Method, params)
		if err != nil {
			return nil, session.ToWire(err)
		}
		return s.Result(call.Method, params, result)
	})
}

func dispatch(ctx context.Context, adapter Adapter, method string, raw json.RawMessage) (json.RawMessage, error) {
	switch method {
	case surfacev1.MethodInitialize:
		var params surfacev1.InitializeParams
		if err := decode(raw, &params); err != nil {
			return nil, err
		}
		return encode(adapter.Initialize(ctx, params))
	case surfacev1.MethodAcknowledge:
		if acknowledger, ok := adapter.(Acknowledger); ok {
			var params surfacev1.AcknowledgeParams
			if err := decode(raw, &params); err != nil {
				return nil, err
			}
			return encode(surfacev1.AcknowledgeResult{}, acknowledger.Acknowledge(ctx, params))
		}
	case surfacev1.MethodReadChange:
		return encode(adapter.ReadChange(ctx))
	case surfacev1.MethodReadRecord:
		if keeper, ok := adapter.(RecordKeeper); ok {
			return encode(keeper.ReadRecord(ctx))
		}
	case surfacev1.MethodReadPrevious:
		if keeper, ok := adapter.(ThreadKeeper); ok {
			return encode(keeper.ReadPrevious(ctx))
		}
	case surfacev1.MethodStillStands:
		var params surfacev1.StillStandsParams
		if err := decode(raw, &params); err != nil {
			return nil, err
		}
		return encode(adapter.StillStands(ctx, params))
	case surfacev1.MethodPublish:
		var params surfacev1.PublishParams
		if err := decode(raw, &params); err != nil {
			return nil, err
		}
		return encode(adapter.Publish(ctx, params))
	case surfacev1.MethodReadMessage:
		if converser, ok := adapter.(Converser); ok {
			var params surfacev1.ReadMessageParams
			if err := decode(raw, &params); err != nil {
				return nil, err
			}
			return encode(converser.ReadMessage(ctx, params))
		}
	case surfacev1.MethodAnswer:
		if converser, ok := adapter.(Converser); ok {
			var params surfacev1.AnswerParams
			if err := decode(raw, &params); err != nil {
				return nil, err
			}
			return encode(surfacev1.AnswerResult{}, converser.Answer(ctx, params))
		}
	}
	return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: method + " is not a method of the protocol"}
}

func decode(raw json.RawMessage, params any) error {
	if err := json.Unmarshal(raw, params); err != nil {
		return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: err.Error()}
	}
	return nil
}

func encode[R any](result R, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}
