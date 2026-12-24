package transport

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func api(t *testing.T) *url.URL {
	t.Helper()
	parsed, err := url.Parse("https://host.test/api")
	require.NoError(t, err)
	return parsed
}

type responder func(*http.Request) (*http.Response, error)

func answering(status int, header http.Header, body io.Reader) responder {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(body)}, nil
	}
}

func get(t *testing.T) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "https://host.test/api/things?page=2", nil)
	require.NoError(t, err)
	return req
}

func TestDo_IsTheAnswerWhateverItsStatus(t *testing.T) {
	for status, succeeded := range map[int]bool{200: true, 204: true, 304: false, 404: false, 500: false} {
		next := NewMockRoundTripper(t)
		next.EXPECT().RoundTrip(mock.Anything).RunAndReturn(answering(status, http.Header{"Link": {"x"}}, strings.NewReader("said"))).Once()

		answer, err := Do(NewClient(api(t), next), get(t))

		require.NoError(t, err)
		assert.Equal(t, Answer{Status: status, Header: http.Header{"Link": {"x"}}, Body: []byte("said")}, answer)
		assert.Equal(t, succeeded, answer.Succeeded(), status)
	}
}

func TestDo_ARequestWithNoAnswerMayBeTriedAgainAndNamesNoQuery(t *testing.T) {
	next := NewMockRoundTripper(t)
	next.EXPECT().RoundTrip(mock.Anything).Return(nil, errors.New("connection refused")).Once()

	_, err := Do(NewClient(api(t), next), get(t))

	assert.Equal(t, &surfacev1.CouldNotRead{Retryable: true, Message: "GET /api/things: connection refused"}, err)
}

func TestDo_AnAnswerCutShortMayBeTriedAgain(t *testing.T) {
	next := NewMockRoundTripper(t)
	next.EXPECT().RoundTrip(mock.Anything).RunAndReturn(answering(200, nil, iotest.ErrReader(errors.New("reset")))).Once()

	_, err := Do(NewClient(api(t), next), get(t))

	assert.True(t, surfacev1.Retryable(err))
	assert.ErrorContains(t, err, "GET /api/things: reading the answer: reset")
}

type endless struct{}

func (endless) Read(into []byte) (int, error) { return len(into), nil }

func TestDo_AnAnswerTooLongIsAFailedReadNeverACutOne(t *testing.T) {
	next := NewMockRoundTripper(t)
	next.EXPECT().RoundTrip(mock.Anything).RunAndReturn(answering(200, nil, endless{})).Once()

	_, err := Do(NewClient(api(t), next), get(t))

	var failed *surfacev1.CouldNotRead
	require.ErrorAs(t, err, &failed)
	assert.False(t, failed.Retryable)
}

func TestDo_ALayersOwnAnswerIsPassedOn(t *testing.T) {
	for _, answered := range []error{&surfacev1.NotPermitted{Message: "no key"}, &surfacev1.CouldNotRead{Message: "no token"}, &surfacev1.NotThisAdapters{Message: "unknown"}} {
		next := NewMockRoundTripper(t)
		next.EXPECT().RoundTrip(mock.Anything).Return(nil, answered).Once()

		_, err := Do(NewClient(api(t), next), get(t))

		assert.Same(t, answered, err)
	}
}

func TestNewClient_NeverFollowsARedirectOffTheOrigin(t *testing.T) {
	for _, elsewhere := range []string{"https://elsewhere.test/api", "http://host.test/api", "https://host.test:8443/api"} {
		next := NewMockRoundTripper(t)
		next.EXPECT().RoundTrip(mock.Anything).RunAndReturn(answering(302, http.Header{"Location": {elsewhere}}, strings.NewReader(""))).Once()

		answer, err := Do(NewClient(api(t), next), get(t))

		require.NoError(t, err)
		assert.Equal(t, 302, answer.Status, elsewhere)
	}
}

func TestNewClient_FollowsRedirectsOnTheOriginUpToABound(t *testing.T) {
	next := NewMockRoundTripper(t)
	next.EXPECT().RoundTrip(mock.Anything).RunAndReturn(answering(302, http.Header{"Location": {"/api/moved"}}, strings.NewReader(""))).Times(maxRedirects)

	_, err := Do(NewClient(api(t), next), get(t))

	assert.ErrorContains(t, err, "stopped after 10 redirects")
}

func TestResolve_KeepsAnEscapedPathAndAddsToItsQuery(t *testing.T) {
	target, err := Resolve(api(t), "/projects/acme%2Fshop?all=1", url.Values{"refs[]": {"a", "b"}})

	require.NoError(t, err)
	assert.Equal(t, "https://host.test/api/projects/acme%2Fshop?all=1&refs%5B%5D=a&refs%5B%5D=b", target.String())
}

func TestResolve_APathThatIsNotOneIsAFailedRead(t *testing.T) {
	_, err := Resolve(api(t), "/%zz", nil)

	var failed *surfacev1.CouldNotRead
	assert.ErrorAs(t, err, &failed)
}

func TestBounded_CutsWhatAHostSaysAndMarksTheCut(t *testing.T) {
	assert.Equal(t, "said", Bounded("  said\n"))
	assert.Equal(t, strings.Repeat("é", 200)+"…", Bounded(strings.Repeat("é", 201)))
}
