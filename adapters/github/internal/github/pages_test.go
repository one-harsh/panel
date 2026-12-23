package github

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestPages_FollowsEveryNextPage(t *testing.T) {
	f := opened(t)
	path := "/repos/acme/shop/issues/42/comments"
	f.rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
		return r.URL.Path == path && r.URL.Query().Get("per_page") == "100" && r.URL.Query().Get("page") == ""
	})).RunAndReturn(replying(200, `[{"node_id":"a"},{"node_id":"b"}]`, http.Header{
		"Link": {`<` + api + path + `?per_page=100&page=2>; rel="next", <` + api + path + `?per_page=100&page=3>; rel="last"`},
	})).Once()
	f.rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool { return r.URL.Query().Get("page") == "2" })).
		RunAndReturn(replying(200, `[{"node_id":"c"}]`, http.Header{"Link": {`<` + api + path + `?per_page=100&page=3>; rel="next"`}})).Once()
	f.rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool { return r.URL.Query().Get("page") == "3" })).
		RunAndReturn(replying(200, `[{"node_id":"d"}]`, http.Header{"Link": {`<` + api + path + `?per_page=100&page=1>; rel="first"`}})).Once()

	var got []comment
	require.NoError(t, f.client.pages(context.Background(), path, collect(&got)))

	var ids []string
	for _, c := range got {
		ids = append(ids, c.NodeID)
	}
	assert.Equal(t, []string{"a", "b", "c", "d"}, ids)
}

func TestPages_NeverAsksAnotherHostForANextPage(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, "/repos/acme/shop/issues/42/comments", 200, `[]`, http.Header{
		"Link": {`<https://elsewhere.test/steal?page=2>; rel="next"`},
	})

	var got []comment
	err := f.client.pages(context.Background(), "/repos/acme/shop/issues/42/comments", collect(&got))

	var failed *surfacev1.CouldNotRead
	require.ErrorAs(t, err, &failed)
	assert.Contains(t, failed.Message, "elsewhere.test")
}

func TestPages_WhatGitHubNamesAsANextPageIsBounded(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, pullPath, 200, `[]`, http.Header{"Link": {`<https://api.github.test/%zz` + strings.Repeat("x", 5000) + `>; rel="next"`}})

	err := f.client.pages(context.Background(), pullPath, func([]byte) error { return nil })

	require.Error(t, err)
	assert.Less(t, len(err.Error()), 400)
}

func TestPages_AListThatNeverEndsIsAFailedReadNotACutOne(t *testing.T) {
	f := opened(t)
	f.rt.EXPECT().RoundTrip(to(http.MethodGet, pullPath)).
		RunAndReturn(replying(200, `[]`, http.Header{"Link": {`<` + api + pullPath + `?page=2>; rel="next"`}})).Times(1000)

	var failed *surfacev1.CouldNotRead
	require.ErrorAs(t, f.client.pages(context.Background(), pullPath, func([]byte) error { return nil }), &failed)
	assert.Contains(t, failed.Message, "more than 1000 pages")
	assert.False(t, failed.Retryable)
}

func TestPages_APageThatIsNotAListIsAFailedRead(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, "/repos/acme/shop/issues/42/comments", 200, `{"message":"odd"}`, nil)

	var got []comment
	var failed *surfacev1.CouldNotRead
	assert.ErrorAs(t, f.client.pages(context.Background(), "/repos/acme/shop/issues/42/comments", collect(&got)), &failed)
}

var page, _ = url.Parse("https://api.github.test/things?per_page=100")

func TestNextPage_IsThePageNamedNext(t *testing.T) {
	for name, links := range map[string][]string{
		"among others":      {`<https://api.github.test/things?page=1>; rel="prev", <https://api.github.test/things?page=3>; rel="next"`},
		"in a later header": {`<https://api.github.test/things?page=1>; rel="first"`, `<https://api.github.test/things?page=3>; rel="next"`},
		"relative":          {`</things?page=3>; rel="next"`},
	} {
		next, err := nextPage(page, http.Header{"Link": links})

		require.NoError(t, err, name)
		assert.Equal(t, "https://api.github.test/things?page=3", next.String(), name)
	}
}

func TestNextPage_NeverOnAnotherHost(t *testing.T) {
	for _, elsewhere := range []string{"http://api.github.test/things?page=2", "https://api.github.test/%zz"} {
		_, err := nextPage(page, http.Header{"Link": {`<` + elsewhere + `>; rel="next"`}})

		assert.Error(t, err, elsewhere)
	}
}
