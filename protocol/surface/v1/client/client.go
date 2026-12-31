// Package client is the calling side of a version 1 session: Panel's side.
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/internal/session"
)

type Transport interface {
	RoundTrip(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error)
	Close(ctx context.Context) error
}

type Options struct {
	Timeout time.Duration
	// Optional: sees each call's outcome once and returns the error the caller
	// gets, so a caller can log it and mask what it carries.
	Observe func(ctx context.Context, method string, id json.RawMessage, err error) error
}

type Client struct {
	transport Transport
	session   *session.Session
	options   Options
	last      atomic.Int64
}

type TimeoutError struct {
	Method string
	Limit  time.Duration
	Err    error
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("jsonrpc: %s was not answered within %s", e.Method, e.Limit)
}

func (e *TimeoutError) Unwrap() error { return e.Err }

func New(transport Transport, options Options) (*Client, error) {
	if options.Timeout <= 0 {
		return nil, fmt.Errorf("a call's timeout must be positive, not %s", options.Timeout)
	}
	s, err := session.New(session.Calling)
	if err != nil {
		return nil, err
	}
	return &Client{transport: transport, session: s, options: options}, nil
}

func (c *Client) call(ctx context.Context, method string, params, result any) error {
	id := json.RawMessage(strconv.FormatInt(c.last.Add(1), 10))
	err := c.exchange(ctx, method, id, params, result)
	return c.observe(ctx, method, id, err)
}

func (c *Client) exchange(ctx context.Context, method string, id json.RawMessage, params, result any) error {
	encoded, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("encoding %s: %w", method, err)
	}
	sent, err := c.session.Params(method, encoded)
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, c.options.Timeout)
	defer cancel()
	answer, err := c.transport.RoundTrip(bounded, &jsonrpc.Call{ID: id, Method: method, Params: sent})
	// Only this call's own deadline is a timeout: a caller that gave up first
	// sees its own reason.
	if err != nil && ctx.Err() == nil && errors.Is(bounded.Err(), context.DeadlineExceeded) {
		return &TimeoutError{Method: method, Limit: c.options.Timeout, Err: session.FromWire(err)}
	}
	if err != nil {
		return session.FromWire(err)
	}
	answer, err = c.session.Result(method, sent, answer)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(answer, result); err != nil {
		return fmt.Errorf("decoding the result of %s: %w", method, err)
	}
	return nil
}

func (c *Client) observe(ctx context.Context, method string, id json.RawMessage, err error) error {
	if c.options.Observe == nil {
		return err
	}
	return c.options.Observe(ctx, method, id, err)
}

func (c *Client) Close(ctx context.Context) error {
	return c.transport.Close(ctx)
}

func (c *Client) Initialize(ctx context.Context, params surfacev1.InitializeParams) (surfacev1.InitializeResult, error) {
	var result surfacev1.InitializeResult
	err := c.call(ctx, surfacev1.MethodInitialize, params, &result)
	return result, err
}

func (c *Client) Acknowledge(ctx context.Context, params surfacev1.AcknowledgeParams) error {
	return c.call(ctx, surfacev1.MethodAcknowledge, params, &surfacev1.AcknowledgeResult{})
}

func (c *Client) ReadChange(ctx context.Context) (surfacev1.ReadChangeResult, error) {
	var result surfacev1.ReadChangeResult
	err := c.call(ctx, surfacev1.MethodReadChange, struct{}{}, &result)
	return result, err
}

func (c *Client) ReadRecord(ctx context.Context) (surfacev1.ReadRecordResult, error) {
	var result surfacev1.ReadRecordResult
	err := c.call(ctx, surfacev1.MethodReadRecord, struct{}{}, &result)
	return result, err
}

func (c *Client) ReadPrevious(ctx context.Context) (surfacev1.ReadPreviousResult, error) {
	var result surfacev1.ReadPreviousResult
	err := c.call(ctx, surfacev1.MethodReadPrevious, struct{}{}, &result)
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

func (c *Client) ReadMessage(ctx context.Context, params surfacev1.ReadMessageParams) (surfacev1.ReadMessageResult, error) {
	var result surfacev1.ReadMessageResult
	err := c.call(ctx, surfacev1.MethodReadMessage, params, &result)
	return result, err
}

func (c *Client) Answer(ctx context.Context, params surfacev1.AnswerParams) error {
	return c.call(ctx, surfacev1.MethodAnswer, params, &surfacev1.AnswerResult{})
}
