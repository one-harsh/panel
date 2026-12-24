package transport

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func following(t *testing.T, links ...http.Header) ([]string, error) {
	t.Helper()
	first, err := Resolve(api(t), "/things", url.Values{"per_page": {"100"}})
	require.NoError(t, err)
	var visited []string
	err = Pages(first, func(page *url.URL) (http.Header, error) {
		visited = append(visited, page.String())
		return links[len(visited)-1], nil
	})
	return visited, err
}

func TestPages_FollowsThePageNamedNextUntilThereIsNone(t *testing.T) {
	visited, err := following(t,
		http.Header{"Link": {`<https://host.test/api/things?page=1>; rel="first", <https://host.test/api/things?page=2>; rel="next"`}},
		http.Header{"Link": {`<https://host.test/api/things?page=1>; rel="prev"`, `<https://host.test/api/things?page=3>; rel="next"`}},
		http.Header{"Link": {`</api/things?page=4>; rel="next"`}},
		http.Header{"Link": {`<https://host.test/api/things?page=1>; rel="first"`}},
	)

	require.NoError(t, err)
	assert.Equal(t, []string{
		"https://host.test/api/things?per_page=100",
		"https://host.test/api/things?page=2",
		"https://host.test/api/things?page=3",
		"https://host.test/api/things?page=4",
	}, visited)
}

func TestPages_NeverVisitsAPageOffTheHostsOrigin(t *testing.T) {
	for _, elsewhere := range []string{"https://elsewhere.test/things?page=2", "http://host.test/api/things?page=2", "https://host.test/%zz" + strings.Repeat("x", 5000)} {
		visited, err := following(t, http.Header{"Link": {`<` + elsewhere + `>; rel="next"`}})

		var failed *surfacev1.CouldNotRead
		require.ErrorAs(t, err, &failed, elsewhere)
		assert.Len(t, visited, 1)
		assert.Less(t, len(failed.Message), 400, "what a host names is bounded")
	}
}

func TestPages_AListThatNeverEndsIsAFailedReadNotACutOne(t *testing.T) {
	first, err := Resolve(api(t), "/things", nil)
	require.NoError(t, err)

	err = Pages(first, func(*url.URL) (http.Header, error) {
		return http.Header{"Link": {`</api/things?page=2>; rel="next"`}}, nil
	})

	assert.Equal(t, &surfacev1.CouldNotRead{Message: "GET /api/things: more than 1000 pages"}, err)
}

func TestPages_APageThatFailsEndsTheReadWithItsReason(t *testing.T) {
	first, err := Resolve(api(t), "/things", nil)
	require.NoError(t, err)
	down := errors.New("down")

	assert.Same(t, down, Pages(first, func(*url.URL) (http.Header, error) { return nil, down }))
}
