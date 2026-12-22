package github

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const pullPath = "/repos/acme/shop/pulls/42"

func read(f fixture) error {
	return f.client.call(context.Background(), http.MethodGet, pullPath, nil, &struct{}{})
}

func TestSend_EachStatusIsOneOfTheProtocolsAnswers(t *testing.T) {
	for status, want := range map[int]struct {
		answer    error
		retryable bool
	}{
		403: {answer: &surfacev1.NotPermitted{}},
		404: {answer: &surfacev1.NotThisAdapters{}},
		410: {answer: &surfacev1.NotThisAdapters{}},
		422: {answer: &surfacev1.CouldNotRead{}},
		500: {answer: &surfacev1.CouldNotRead{}, retryable: true},
		502: {answer: &surfacev1.CouldNotRead{}, retryable: true},
	} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			f := opened(t)
			f.on(http.MethodGet, pullPath, status, `{"message":"GitHub says why"}`, nil)

			err := read(f)

			require.Error(t, err)
			assert.IsType(t, want.answer, err)
			assert.Contains(t, err.Error(), "GitHub says why")
			assert.Contains(t, err.Error(), "GET "+pullPath)
			assert.Equal(t, want.retryable, surfacev1.Retryable(err))
		})
	}
}

func TestSend_ARateLimitIsAnsweredAtOnceForPanelToTryAgain(t *testing.T) {
	for name, header := range map[string]http.Header{
		"a 429":                          {},
		"a 403, the primary limit spent": {"X-Ratelimit-Remaining": {"0"}},
		"a 403, a secondary limit":       {"Retry-After": {"60"}},
	} {
		t.Run(name, func(t *testing.T) {
			status := 403
			if name == "a 429" {
				status = 429
			}
			f := opened(t)
			f.on(http.MethodGet, pullPath, status, `{"message":"API rate limit exceeded"}`, header)

			var failed *surfacev1.CouldNotRead
			require.ErrorAs(t, read(f), &failed)
			assert.True(t, failed.Retryable)
			assert.Contains(t, failed.Message, "GitHub's rate limit")
		})
	}
}

func TestSend_WhatGitHubSaysIsBounded(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, pullPath, 422, `{"message":"`+strings.Repeat("x", 5000)+`"}`, nil)

	assert.Less(t, len(read(f).Error()), 400)
}

func TestSend_AHostThatCannotBeReachedMayBeTriedAgain(t *testing.T) {
	f := opened(t)
	f.rt.EXPECT().RoundTrip(mock.Anything).Return(nil, errors.New("connection refused")).Once()

	err := read(f)

	var failed *surfacev1.CouldNotRead
	require.ErrorAs(t, err, &failed)
	assert.True(t, failed.Retryable)
	assert.Equal(t, "GET "+pullPath+": connection refused", failed.Message)
}

func TestSend_AnAnswerThatIsNotJSONIsAFailedRead(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, pullPath, 200, `<html>`, nil)

	var failed *surfacev1.CouldNotRead
	assert.ErrorAs(t, read(f), &failed)
}
