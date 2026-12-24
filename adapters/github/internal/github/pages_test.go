package github

import (
	"context"
	"net/http"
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

func TestPages_APageThatIsNotAListIsAFailedRead(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, "/repos/acme/shop/issues/42/comments", 200, `{"message":"odd"}`, nil)

	var got []comment
	var failed *surfacev1.CouldNotRead
	assert.ErrorAs(t, f.client.pages(context.Background(), "/repos/acme/shop/issues/42/comments", collect(&got)), &failed)
}
