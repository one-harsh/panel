package client

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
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

func waiting(ctx context.Context) (json.RawMessage, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestClient_ASessionAsTheGuideShowsIt(t *testing.T) {
	change := `{"repository":"acme/shop","head":"` + head + `","target":"main","merge_base":"` + head + `"}`
	client, err := New(transportAnswering(t, map[string]func(context.Context) (json.RawMessage, error){
		surfacev1.MethodInitialize:   raw(`{"version":"1.0-draft","capabilities":{"reads":{"issues":true},"threads":{"lines":true,"replies":true},"previous_review":true,"record":true,"acknowledge":true}}`),
		surfacev1.MethodAcknowledge:  raw(`{}`),
		surfacev1.MethodReadRecord:   raw(`{"record":"1.H4sI"}`),
		surfacev1.MethodReadPrevious: raw(`{"threads":[{"thread":"T1","finding":"f1","resolved_by":"person","resolver":"reviewer"}]}`),
		surfacev1.MethodReadChange:   raw(`{"change":` + change + `,"description":"Name the amount","issues":[{"reference":"#12","title":"t","body":"b"}]}`),
		surfacev1.MethodStillStands:  raw(`{"stands":true,"now":` + change + `}`),
	}), Options{Timeout: time.Second})
	require.NoError(t, err)

	declared, initErr := client.Initialize(t.Context(), initialize)
	markErr := client.Acknowledge(t.Context(), surfacev1.AcknowledgeParams{Request: "4051"})
	read, readErr := client.ReadChange(t.Context())
	kept, keptErr := client.ReadRecord(t.Context())
	previous, previousErr := client.ReadPrevious(t.Context())
	standing, standsErr := client.StillStands(t.Context(), surfacev1.StillStandsParams{Change: read.Change})

	require.NoError(t, initErr)
	require.NoError(t, markErr)
	require.NoError(t, keptErr)
	assert.Equal(t, "1.H4sI", *kept.Record)
	require.NoError(t, previousErr)
	assert.Equal(t, surfacev1.ThreadResolvedByPerson, *previous.Threads[0].ResolvedBy)
	assert.True(t, *declared.Capabilities.Reads.Issues)
	require.NoError(t, readErr)
	assert.Equal(t, []surfacev1.Issue{{Reference: "#12", Title: "t", Body: "b"}}, read.Issues)
	require.NoError(t, standsErr)
	assert.True(t, standing.Stands)
}

func TestClient_WhatFailsACall(t *testing.T) {
	for name, tc := range map[string]struct {
		answer func(context.Context) (json.RawMessage, error)
		check  func(t *testing.T, err error)
	}{
		"an incoherent declaration, refused by the contract": {raw(`{"version":"1.0-draft","capabilities":{"threads":{"replies":true}}}`), func(t *testing.T, err error) {
			assert.ErrorContains(t, err, "initialize's result breaks the protocol")
		}},
		"an adapter's error, as the contract names it": {func(context.Context) (json.RawMessage, error) {
			return nil, &jsonrpc.Error{Code: surfacev1.CodeNoSharedVersion, Message: "only 2.0"}
		}, func(t *testing.T, err error) { assert.Equal(t, &surfacev1.NoSharedVersion{Message: "only 2.0"}, err) }},
		"no answer in time": {waiting, func(t *testing.T, err error) {
			var timeout *TimeoutError
			assert.ErrorAs(t, err, &timeout)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			var observed error
			masked := errors.New("masked")
			client, err := New(transportAnswering(t, map[string]func(context.Context) (json.RawMessage, error){surfacev1.MethodInitialize: tc.answer}), Options{
				Timeout: 10 * time.Millisecond,
				Observe: func(_ context.Context, _ string, _ json.RawMessage, err error) error {
					observed = err
					return masked
				},
			})
			require.NoError(t, err)

			_, err = client.Initialize(t.Context(), initialize)

			tc.check(t, observed)
			assert.Equal(t, masked, err, "the caller gets the error Observe returns")
		})
	}
}

func TestClient_ObserveSeesEachCallOnceByTheIDItCarries(t *testing.T) {
	var sent, observed []string
	transport := NewMockTransport(t)
	transport.EXPECT().RoundTrip(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
		sent = append(sent, string(call.ID))
		return json.RawMessage(`{"version":"1.0-draft","capabilities":{}}`), nil
	})
	client, err := New(transport, Options{Timeout: time.Second, Observe: func(_ context.Context, method string, id json.RawMessage, err error) error {
		observed = append(observed, method+" "+string(id))
		return err
	}})
	require.NoError(t, err)

	_, first := client.Initialize(t.Context(), initialize)
	_, second := client.Initialize(t.Context(), initialize)

	require.NoError(t, first)
	require.NoError(t, second)
	assert.Equal(t, []string{"1", "2"}, sent)
	assert.Equal(t, []string{"initialize 1", "initialize 2"}, observed)
}

func TestClient_ARefusedHandshakeUnlocksNothing(t *testing.T) {
	transport := NewMockTransport(t)
	transport.EXPECT().RoundTrip(mock.Anything, mock.Anything).
		Return(json.RawMessage(`{"version":"1.0-draft","capabilities":{"threads":{"replies":true}}}`), nil).Once()
	client, err := New(transport, Options{Timeout: time.Second})
	require.NoError(t, err)

	_, initErr := client.Initialize(t.Context(), initialize)
	_, readErr := client.ReadChange(t.Context())

	assert.ErrorContains(t, initErr, "initialize's result breaks the protocol")
	var rpc *jsonrpc.Error
	require.ErrorAs(t, readErr, &rpc)
	assert.Equal(t, jsonrpc.CodeInvalidRequest, rpc.Code, "nothing but initialize until a declaration has passed the contract")
}

func TestClient_OnlyItsOwnDeadlineIsATimeout(t *testing.T) {
	client, err := New(transportAnswering(t, map[string]func(context.Context) (json.RawMessage, error){surfacev1.MethodInitialize: waiting}),
		Options{Timeout: 5 * time.Millisecond})
	require.NoError(t, err)
	patient, err := New(transportAnswering(t, map[string]func(context.Context) (json.RawMessage, error){surfacev1.MethodInitialize: waiting}),
		Options{Timeout: time.Hour})
	require.NoError(t, err)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	_, timedOut := client.Initialize(t.Context(), initialize)
	_, gaveUp := patient.Initialize(cancelled, initialize)

	var timeout *TimeoutError
	assert.ErrorAs(t, timedOut, &timeout)
	assert.EqualError(t, timedOut, "jsonrpc: initialize was not answered within 5ms")
	assert.ErrorIs(t, timedOut, context.DeadlineExceeded)
	assert.ErrorIs(t, gaveUp, context.Canceled, "a caller that gave up first sees its own reason")
	assert.NotErrorAs(t, gaveUp, &timeout)
}

func TestClient_ATimeoutCarriesTheContractsError(t *testing.T) {
	refusedAtTheDeadline := func(ctx context.Context) (json.RawMessage, error) {
		<-ctx.Done()
		return nil, &jsonrpc.Error{Code: surfacev1.CodeNoSharedVersion, Message: "only 2.0"}
	}
	client, err := New(transportAnswering(t, map[string]func(context.Context) (json.RawMessage, error){surfacev1.MethodInitialize: refusedAtTheDeadline}),
		Options{Timeout: 5 * time.Millisecond})
	require.NoError(t, err)

	_, err = client.Initialize(t.Context(), initialize)

	var timeout *TimeoutError
	var refused *surfacev1.NoSharedVersion
	assert.ErrorAs(t, err, &timeout)
	assert.ErrorAs(t, err, &refused, "what the timeout wraps is read back through the contract")
}

func TestClient_ClosingClosesTheTransport(t *testing.T) {
	transport := NewMockTransport(t)
	transport.EXPECT().Close(mock.Anything).Return(nil).Once()
	client, err := New(transport, Options{Timeout: time.Second})
	require.NoError(t, err)

	assert.NoError(t, client.Close(t.Context()))
}

func TestNew_RefusesACallWithoutATimeout(t *testing.T) {
	_, err := New(NewMockTransport(t), Options{})

	assert.ErrorContains(t, err, "a call's timeout must be positive")
}
