package client

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/internal/middleware"
)

const head = "9f2c0000000000000000000000000000000000aa"

var initialize = surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "acme/shop", Change: "42"}

// The transport's mock answering each method with a raw result, or failing as
// the case says.
func transportAnswering(t *testing.T, answers map[string]func(ctx context.Context) (json.RawMessage, error)) *MockTransport {
	t.Helper()
	transport := NewMockTransport(t)
	transport.EXPECT().RoundTrip(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
		return answers[call.Method](ctx)
	}).Maybe()
	return transport
}

func raw(result string) func(context.Context) (json.RawMessage, error) {
	return func(context.Context) (json.RawMessage, error) { return json.RawMessage(result), nil }
}

func TestClient_ASessionAsTheGuideShowsIt(t *testing.T) {
	change := `{"repository":"acme/shop","head":"` + head + `","target":"main","merge_base":"` + head + `"}`
	client, err := New(transportAnswering(t, map[string]func(context.Context) (json.RawMessage, error){
		surfacev1.MethodInitialize:  raw(`{"version":"1.0","capabilities":{"reads":{"issues":true}}}`),
		surfacev1.MethodReadChange:  raw(`{"change":` + change + `,"description":"Name the amount","issues":[{"reference":"#12","title":"t","body":"b"}]}`),
		surfacev1.MethodStillStands: raw(`{"stands":true,"now":` + change + `}`),
	}), unscoped, Options{Timeout: time.Second})
	require.NoError(t, err)

	declared, initErr := client.Initialize(t.Context(), initialize)
	read, readErr := client.ReadChange(t.Context())
	standing, standsErr := client.StillStands(t.Context(), surfacev1.StillStandsParams{Change: read.Change})

	require.NoError(t, initErr)
	assert.True(t, *declared.Capabilities.Reads.Issues)
	require.NoError(t, readErr)
	assert.Equal(t, []surfacev1.Issue{{Reference: "#12", Title: "t", Body: "b"}}, read.Issues)
	require.NoError(t, standsErr)
	assert.True(t, standing.Stands)
}

func TestClient_WhatFailsACall(t *testing.T) {
	waiting := func(ctx context.Context) (json.RawMessage, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	for name, tc := range map[string]struct {
		answer func(context.Context) (json.RawMessage, error)
		check  func(t *testing.T, err error)
	}{
		"an incoherent declaration, refused by the contract": {raw(`{"version":"1.0","capabilities":{"threads":{"replies":true}}}`), func(t *testing.T, err error) {
			assert.ErrorContains(t, err, "initialize's result breaks the protocol")
		}},
		"an adapter's error, as the contract names it": {func(context.Context) (json.RawMessage, error) {
			return nil, &jsonrpc.Error{Code: surfacev1.CodeNoSharedVersion, Message: "only 2.0"}
		}, func(t *testing.T, err error) { assert.Equal(t, &surfacev1.NoSharedVersion{Message: "only 2.0"}, err) }},
		"no answer in time": {waiting, func(t *testing.T, err error) {
			var timeout *middleware.TimeoutError
			assert.ErrorAs(t, err, &timeout)
		}},
		"a panic below": {func(context.Context) (json.RawMessage, error) { panic("transport bug") }, func(t *testing.T, err error) {
			var panicked *middleware.PanicError
			assert.ErrorAs(t, err, &panicked)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			var outer, scoped error
			client, err := New(transportAnswering(t, map[string]func(context.Context) (json.RawMessage, error){surfacev1.MethodInitialize: tc.answer}), func(ctx context.Context, _ *jsonrpc.Call) (context.Context, func(error)) {
				return ctx, func(err error) { scoped = err }
			}, Options{
				Timeout: 10 * time.Millisecond,
				Outer: []jsonrpc.Middleware{func(next jsonrpc.Handler) jsonrpc.Handler {
					return func(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
						result, err := next(ctx, call)
						outer = err
						return result, err
					}
				}},
			})
			require.NoError(t, err)

			_, err = client.Initialize(t.Context(), initialize)

			tc.check(t, err)
			assert.Equal(t, err, outer, "the caller's own layer sees the call's outcome")
			assert.Error(t, scoped, "the scope hears of the failure")
		})
	}
}

func TestNew_RefusesACallWithoutATimeout(t *testing.T) {
	_, err := New(NewMockTransport(t), unscoped, Options{})

	assert.ErrorContains(t, err, "a call's timeout must be positive")
}

func unscoped(ctx context.Context, _ *jsonrpc.Call) (context.Context, func(error)) {
	return ctx, func(error) {}
}
