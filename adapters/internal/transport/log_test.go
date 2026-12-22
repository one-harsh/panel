package transport

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const secret = "ghs_atokenthatmustneverleak"

func asked(t *testing.T) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "https://host.test/repos/acme/shop?page=2&per_page=100", strings.NewReader(`{"token":"`+secret+`"}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+secret)
	return req
}

func TestRequestLog_SaysWhatWasAskedAndHowItWent(t *testing.T) {
	next := NewMockRoundTripper(t)
	next.EXPECT().RoundTrip(mock.Anything).RunAndReturn(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusForbidden, Header: http.Header{"X-Token": {secret}},
			Body: io.NopCloser(strings.NewReader(secret))}, nil
	}).Once()
	var log strings.Builder

	resp, err := RequestLog(next, &log, "panel-test").RoundTrip(asked(t))

	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, secret, string(body), "the answer is passed on as it came")
	assert.Regexp(t, `^panel-test: POST host.test/repos/acme/shop: 403 Forbidden in \d+m?s\n$`, log.String())
	assert.NotContains(t, log.String(), "page", "no query value")
	assert.NotContains(t, log.String(), secret, "no header or body")
}

func TestRequestLog_ARequestWithNoAnswerIsLoggedAndItsFailurePassedOn(t *testing.T) {
	failed := errors.New("connection refused")
	next := NewMockRoundTripper(t)
	next.EXPECT().RoundTrip(mock.Anything).Return(nil, failed).Once()
	var log strings.Builder

	resp, err := RequestLog(next, &log, "panel-test").RoundTrip(asked(t))
	if resp != nil {
		resp.Body.Close()
	}

	assert.Same(t, failed, err)
	assert.Regexp(t, `^panel-test: POST host.test/repos/acme/shop: no answer after \d+m?s\n$`, log.String())
}
