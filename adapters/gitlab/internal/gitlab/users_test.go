package gitlab

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestUser_IsTheOneTheTokenBelongsTo(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(instance + "/api/v4/user")).RunAndReturn(replying(200, `{"id":900,"username":"panel"}`, nil)).Once()

	user, err := client.User(context.Background())

	require.NoError(t, err)
	assert.Equal(t, int64(900), user)
}

func TestRole_IsNoneForNoMemberAndAFailedReadIsNeverNone(t *testing.T) {
	role := func(answer responder) (int, error) {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(asking(projects + "7/members/all/900")).RunAndReturn(answer).Once()
		return client.Role(context.Background(), "7", 900)
	}

	got, err := role(replying(200, `{"id":900,"username":"panel","access_level":20}`, nil))
	require.NoError(t, err)
	assert.Equal(t, 20, got)

	got, err = role(replying(404, `{"message":"404 Not found"}`, nil))
	require.NoError(t, err)
	assert.Zero(t, got)

	_, err = role(replying(502, ``, nil))
	assert.True(t, surfacev1.Retryable(err))
}

func TestIsPerson_OnlyWhereGitLabSaysTheAccountIsNoBot(t *testing.T) {
	asked := func(answer responder) (bool, error) {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(asking(instance + "/api/v4/users/12")).RunAndReturn(answer).Once()
		return client.IsPerson(context.Background(), 12)
	}
	for body, want := range map[string]bool{`{"id":12,"bot":false}`: true, `{"id":12,"bot":true}`: false, `{"id":12}`: false} {
		got, err := asked(replying(200, body, nil))
		require.NoError(t, err)
		assert.Equal(t, want, got, body)
	}

	got, err := asked(replying(404, `{"message":"404 User Not Found"}`, nil))
	require.NoError(t, err)
	assert.False(t, got)

	_, err = asked(replying(502, ``, nil))
	assert.True(t, surfacev1.Retryable(err))
}
