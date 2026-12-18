// Package server is the answering side of a version 1 session: an adapter's
// side.
package server

import (
	"context"
	"encoding/json"
	"io"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/internal/middleware"
)

// Outermost first: Scoped, Recover, MapErrors, Validate, Enforce, so an
// adapter's own result is held to what it declared before it is checked.
func Serve(ctx context.Context, r io.Reader, w io.Writer, adapter Adapter, scope jsonrpc.Scope) error {
	validate, err := middleware.Validate()
	if err != nil {
		return err
	}
	chain := []jsonrpc.Middleware{middleware.Scoped(scope), middleware.Recover(), middleware.MapErrors(middleware.Answering), validate, middleware.Enforce(middleware.Answering)}
	return jsonrpc.Serve(ctx, r, w, jsonrpc.Chain(dispatch(adapter), chain...))
}

type Adapter interface {
	Initialize(ctx context.Context, params surfacev1.InitializeParams) (surfacev1.InitializeResult, error)
	ReadChange(ctx context.Context) (surfacev1.ReadChangeResult, error)
	StillStands(ctx context.Context, params surfacev1.StillStandsParams) (surfacev1.StillStandsResult, error)
	Publish(ctx context.Context, params surfacev1.PublishParams) (surfacev1.PublishResult, error)
}

func dispatch(adapter Adapter) jsonrpc.Handler {
	return func(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
		switch call.Method {
		case surfacev1.MethodInitialize:
			var params surfacev1.InitializeParams
			if err := decode(call, &params); err != nil {
				return nil, err
			}
			return encode(adapter.Initialize(ctx, params))
		case surfacev1.MethodReadChange:
			return encode(adapter.ReadChange(ctx))
		case surfacev1.MethodStillStands:
			var params surfacev1.StillStandsParams
			if err := decode(call, &params); err != nil {
				return nil, err
			}
			return encode(adapter.StillStands(ctx, params))
		case surfacev1.MethodPublish:
			var params surfacev1.PublishParams
			if err := decode(call, &params); err != nil {
				return nil, err
			}
			return encode(adapter.Publish(ctx, params))
		}
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: call.Method + " is not a method of the protocol"}
	}
}

func decode(call *jsonrpc.Call, params any) error {
	if err := json.Unmarshal(call.Params, params); err != nil {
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
