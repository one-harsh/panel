// Package client is the calling side of a version 1 session: Panel's side.
package client

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/internal/middleware"
)

type Transport interface {
	RoundTrip(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error)
}

type Options struct {
	Timeout time.Duration
	// Optional: the caller's own layers, outermost of all, so they see every
	// call and every error as the rest of the chain left it.
	Outer []jsonrpc.Middleware
}

type Client struct {
	rpc *jsonrpc.Client
}

// Outermost first: Outer, Scoped, Recover, Timeout, MapErrors, Validate,
// Enforce. Enforce sits inside validation so what was not declared is dropped
// before the rest of an answer is checked; Scoped sits outside Recover so a
// panic is a call's outcome like any other.
func New(transport Transport, scope jsonrpc.Scope, options Options) (*Client, error) {
	if options.Timeout <= 0 {
		return nil, fmt.Errorf("a call's timeout must be positive, not %s", options.Timeout)
	}
	validate, err := middleware.Validate()
	if err != nil {
		return nil, err
	}
	chain := append([]jsonrpc.Middleware{}, options.Outer...)
	chain = append(chain, middleware.Scoped(scope), middleware.Recover(), middleware.Timeout(options.Timeout), middleware.MapErrors(middleware.Calling), validate, middleware.Enforce(middleware.Calling))
	return &Client{rpc: jsonrpc.NewClient(transport.RoundTrip, chain...)}, nil
}

func (c *Client) call(ctx context.Context, method string, params, result any) error {
	answer, err := c.rpc.Call(ctx, method, params)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(answer, result); err != nil {
		return fmt.Errorf("decoding the result of %s: %w", method, err)
	}
	return nil
}

func (c *Client) Initialize(ctx context.Context, params surfacev1.InitializeParams) (surfacev1.InitializeResult, error) {
	var result surfacev1.InitializeResult
	err := c.call(ctx, surfacev1.MethodInitialize, params, &result)
	return result, err
}

func (c *Client) ReadChange(ctx context.Context) (surfacev1.ReadChangeResult, error) {
	var result surfacev1.ReadChangeResult
	err := c.call(ctx, surfacev1.MethodReadChange, struct{}{}, &result)
	return result, err
}

func (c *Client) StillStands(ctx context.Context, params surfacev1.StillStandsParams) (surfacev1.StillStandsResult, error) {
	var result surfacev1.StillStandsResult
	err := c.call(ctx, surfacev1.MethodStillStands, params, &result)
	return result, err
}

func (c *Client) Publish(ctx context.Context, params surfacev1.PublishParams) (surfacev1.PublishResult, error) {
	var result surfacev1.PublishResult
	err := c.call(ctx, surfacev1.MethodPublish, params, &result)
	return result, err
}
