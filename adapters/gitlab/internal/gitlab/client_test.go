package gitlab

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func read(client *Client) error {
	return client.get(context.Background(), "/things", nil, &struct{}{})
}

func TestNew_ReachesTheInstanceNamedUnderAnyPath(t *testing.T) {
	for given, api := range map[string]string{
		"https://gitlab.com":                "https://gitlab.com/api/v4",
		"https://gitlab.example.com/":       "https://gitlab.example.com/api/v4",
		"https://example.com:8443/gitlab":   "https://example.com:8443/gitlab/api/v4",
		"https://example.com/tools/gitlab/": "https://example.com/tools/gitlab/api/v4",
	} {
		rt := NewMockRoundTripper(t)
		rt.EXPECT().RoundTrip(asking(api + "/things")).RunAndReturn(replying(200, `{}`, nil)).Once()
		client, err := New(rt, io.Discard, Options{BaseURL: given, Token: token})
		require.NoError(t, err)

		assert.NoError(t, read(client), given)
	}
}

func TestNew_RefusesWhatIsNotAnInstanceWithoutQuotingIt(t *testing.T) {
	for _, given := range []string{
		"", "gitlab.example.com", "http://gitlab.example.com", "https://", "https://gitlab.example.com/%zz",
		"https://user:s3cret@gitlab.example.com", "https://gitlab.example.com?private_token=s3cret", "https://gitlab.example.com#s3cret",
		"https://gitlab.example.com/api/v4", "https://example.com/gitlab/api/v4/",
	} {
		_, err := New(NewMockRoundTripper(t), io.Discard, Options{BaseURL: given, Token: token})

		require.Error(t, err, given)
		assert.NotContains(t, err.Error(), "s3cret")
	}
}

func TestTokenAuth_TheTokenGoesToTheInstanceAlone(t *testing.T) {
	client, rt := reaching(t)
	auth := tokenAuth{next: rt, api: client.api, token: token}
	for _, elsewhere := range []string{"https://elsewhere.test/api/v4/things", "http://gitlab.example.test/api/v4/things"} {
		rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
			return r.URL.String() == elsewhere && r.Header.Get("PRIVATE-TOKEN") == ""
		})).RunAndReturn(replying(200, "", nil)).Once()
		req, err := http.NewRequest(http.MethodGet, elsewhere, nil)
		require.NoError(t, err)

		resp, err := auth.RoundTrip(req)

		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}
}

func TestGet_NeverFollowsARedirectElsewhere(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(instance + "/api/v4/things")).
		RunAndReturn(replying(302, "", http.Header{"Location": {"https://elsewhere.test/steal"}})).Once()

	var failed *surfacev1.CouldNotRead
	require.ErrorAs(t, read(client), &failed)
	assert.Contains(t, failed.Message, "302")
	assert.False(t, failed.Retryable)
}

func TestGet_EachStatusIsOneOfTheProtocolsAnswers(t *testing.T) {
	for status, want := range map[int]struct {
		answer    error
		retryable bool
	}{
		400: {answer: &surfacev1.CouldNotRead{}},
		401: {answer: &surfacev1.NotPermitted{}},
		403: {answer: &surfacev1.NotPermitted{}},
		404: {answer: &surfacev1.NotThisAdapters{}},
		429: {answer: &surfacev1.CouldNotRead{}, retryable: true},
		500: {answer: &surfacev1.CouldNotRead{}, retryable: true},
		503: {answer: &surfacev1.CouldNotRead{}, retryable: true},
	} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			client, rt := reaching(t)
			rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(replying(status, `{"message":"GitLab says why"}`, nil)).Once()

			err := read(client)

			require.Error(t, err)
			assert.IsType(t, want.answer, err)
			assert.Contains(t, err.Error(), "GET /api/v4/things: "+strconv.Itoa(status))
			assert.Contains(t, err.Error(), "GitLab says why")
			assert.Equal(t, want.retryable, surfacev1.Retryable(err))
		})
	}
}

func TestGet_SaysWhyInEachFormGitLabGivesIt(t *testing.T) {
	for body, want := range map[string]string{
		`{"message":"404 Project Not Found"}`: ": 404 Project Not Found (",
		`{"error":"insufficient_scope","error_description":"The request requires higher privileges.","scope":"api read_api"}`: ": insufficient_scope; The request requires higher privileges.; api read_api (",
		`{"message":{"base":["is too long"]}}`: `: {"base":["is too long"]} (`,
		`Retry later`:                          "404 Not Found (",
		`{}`:                                   "404 Not Found (",
	} {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(replying(404, body, nil)).Once()

		assert.ErrorContains(t, read(client), want)
	}
}

func TestGet_WhatGitLabSaysIsBounded(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(replying(400, `{"message":"`+strings.Repeat("x", 5000)+`"}`, nil)).Once()

	assert.Less(t, len(read(client).Error()), 400)
}

func TestGet_AHostThatCannotBeReachedMayBeTriedAgain(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(mock.Anything).Return(nil, errors.New("connection refused")).Once()

	assert.True(t, surfacev1.Retryable(read(client)))
}

func TestGet_AnAnswerThatIsNotJSONIsAFailedRead(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(replying(200, `<html>Sign in</html>`, nil)).Once()

	var failed *surfacev1.CouldNotRead
	require.ErrorAs(t, read(client), &failed)
	assert.False(t, failed.Retryable)
}
