package adapter

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// A merge request event on merge request !5 of acme/tools/shop, project 7, by ann.
func event(attributes, changes string) []byte {
	return []byte(`{"object_kind":"merge_request","user":{"id":6,"username":"ann"},
		"project":{"id":7,"path_with_namespace":"acme/tools/shop"},
		"object_attributes":{"iid":5,"state":"opened","last_commit":{"id":"` + string(head) + `"},` + attributes + `},"changes":{` + changes + `}}`)
}

// Merge request !5 as GitLab shows it, with the event's head and Panel asked to review.
var standing = gitlab.MergeRequest{Open: true, Head: head, Reviewers: []gitlab.Account{{ID: 8}, {ID: panel}}}

const (
	panelAdded     = `"reviewers":{"previous":[],"current":[{"id":900,"re_requested":false}]}`
	panelAskedOnce = `"reviewers":{"previous":[{"id":900,"re_requested":false}],"current":[{"id":900,"re_requested":true}]}`
)

func TestAsksReview_AnOpeningPushReadinessOrRequestByADeveloperIsReviewed(t *testing.T) {
	for name, tc := range map[string]struct {
		payload    []byte
		asksPanels bool
	}{
		"opened":                     {event(`"action":"open","draft":false`, ""), false},
		"reopened":                   {event(`"action":"reopen","draft":false`, ""), false},
		"pushed to":                  {event(`"action":"update","oldrev":"f18e"`, ""), false},
		"marked ready":               {event(`"action":"update","draft":false`, `"draft":{"previous":true,"current":false}`), false},
		"Panel's review requested":   {event(`"action":"update"`, panelAdded), true},
		"Panel asked again":          {event(`"action":"update"`, panelAskedOnce), true},
		"a draft that asked Panel":   {event(`"action":"update","draft":true`, panelAdded), true},
		"Panel added beside another": {event(`"action":"update"`, `"reviewers":{"previous":[{"id":8}],"current":[{"id":8},{"id":900}]}`), true},
	} {
		t.Run(name, func(t *testing.T) {
			host := NewMockHost(t)
			if tc.asksPanels {
				host.EXPECT().User(ctx).Return(panel, nil).Once()
			}
			host.EXPECT().IsPerson(ctx, ann.ID).Return(true, nil).Once()
			host.EXPECT().Role(ctx, shop, ann.ID).Return(gitlab.Developer, nil).Once()
			host.EXPECT().MergeRequest(ctx, shop, 5).Return(standing, nil).Once()

			iid, err := New(host, io.Discard, Options{}).AsksReview(ctx, tc.payload, shop)

			require.NoError(t, err)
			assert.Equal(t, 5, iid)
		})
	}
}

func TestAsksReview_AnEventThatAsksNothingReachesNoHost(t *testing.T) {
	for name, tc := range map[string]struct {
		payload []byte
		project string
	}{
		"a comment":               {[]byte(`{"object_kind":"note","user":{"id":6},"project":{"id":7,"path_with_namespace":"acme/tools/shop"},"object_attributes":{"action":"create"}}`), shop},
		"another project's event": {event(`"action":"open"`, ""), "acme/tools/ledger"},
		"a closed merge request":  {[]byte(`{"object_kind":"merge_request","project":{"path_with_namespace":"acme/tools/shop"},"object_attributes":{"iid":5,"state":"closed","action":"close"}}`), shop},
		"a draft opened":          {event(`"action":"open","draft":true`, ""), shop},
		"a push to a draft":       {event(`"action":"update","draft":true,"oldrev":"f18e"`, ""), shop},
		"marked a draft":          {event(`"action":"update","draft":true`, `"draft":{"previous":false,"current":true}`), shop},
		"approved":                {event(`"action":"approved"`, ""), shop},
		"a title edited":          {event(`"action":"update"`, `"title":{"previous":"a","current":"b"}`), shop},
	} {
		t.Run(name, func(t *testing.T) {
			iid, err := New(NewMockHost(t), io.Discard, Options{}).AsksReview(ctx, tc.payload, tc.project)

			require.NoError(t, err)
			assert.Zero(t, iid)
		})
	}
}

func TestAsksReview_AReviewersChangeThatDoesNotAskPanelIsNoReview(t *testing.T) {
	for name, changes := range map[string]string{
		"someone else requested":    `"reviewers":{"previous":[],"current":[{"id":8}]}`,
		"Panel's request removed":   `"reviewers":{"previous":[{"id":900}],"current":[]}`,
		"Panel stays, asked before": `"reviewers":{"previous":[{"id":900,"re_requested":true}],"current":[{"id":900,"re_requested":true},{"id":8}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			host := NewMockHost(t)
			host.EXPECT().User(ctx).Return(panel, nil).Once()

			iid, err := New(host, io.Discard, Options{}).AsksReview(ctx, event(`"action":"update"`, changes), shop)

			require.NoError(t, err)
			assert.Zero(t, iid)
		})
	}
}

func TestAsksReview_OnlyAPersonWhoMayPushStartsAReview(t *testing.T) {
	for name, tc := range map[string]struct {
		person bool
		role   int
		iid    int
	}{
		"a reporter":          {true, gitlab.Developer - 10, 0},
		"no member":           {true, 0, 0},
		"a developer":         {true, gitlab.Developer, 5},
		"a maintainer":        {true, gitlab.Developer + 10, 5},
		"a bot with any role": {false, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			host := NewMockHost(t)
			host.EXPECT().User(ctx).Return(panel, nil).Once()
			host.EXPECT().IsPerson(ctx, ann.ID).Return(tc.person, nil).Once()
			if tc.person {
				host.EXPECT().Role(ctx, shop, ann.ID).Return(tc.role, nil).Once()
			}
			if tc.iid > 0 {
				host.EXPECT().MergeRequest(ctx, shop, 5).Return(standing, nil).Once()
			}

			iid, err := New(host, io.Discard, Options{}).AsksReview(ctx, event(`"action":"update"`, panelAdded), shop)

			require.NoError(t, err)
			assert.Equal(t, tc.iid, iid)
		})
	}
}

func TestAsksReview_WhatCannotBeReadOrAskedFails(t *testing.T) {
	down := &surfacev1.CouldNotRead{Message: "down", Retryable: true}

	_, err := New(NewMockHost(t), io.Discard, Options{}).AsksReview(ctx, []byte("not json"), shop)
	assert.Error(t, err)

	host := NewMockHost(t)
	host.EXPECT().User(ctx).Return(0, down).Once()
	_, err = New(host, io.Discard, Options{}).AsksReview(ctx, event(`"action":"update"`, panelAdded), shop)
	assert.ErrorIs(t, err, down)

	host = NewMockHost(t)
	host.EXPECT().IsPerson(ctx, ann.ID).Return(true, nil).Once()
	host.EXPECT().Role(ctx, shop, ann.ID).Return(0, down).Once()
	_, err = New(host, io.Discard, Options{}).AsksReview(ctx, event(`"action":"open"`, ""), shop)
	assert.ErrorIs(t, err, down)

	host = NewMockHost(t)
	host.EXPECT().IsPerson(ctx, ann.ID).Return(true, nil).Once()
	host.EXPECT().Role(ctx, shop, ann.ID).Return(gitlab.Developer, nil).Once()
	host.EXPECT().MergeRequest(ctx, shop, 5).Return(gitlab.MergeRequest{}, down).Once()
	_, err = New(host, io.Discard, Options{}).AsksReview(ctx, event(`"action":"open"`, ""), shop)
	assert.ErrorIs(t, err, down)
}

func TestAsksReview_TheRoleIsLookedUpOnThePipelinesProjectNotThePayloadsID(t *testing.T) {
	payload := []byte(`{"object_kind":"merge_request","user":{"id":6,"username":"ann"},
		"project":{"id":99,"path_with_namespace":"acme/tools/shop"},
		"object_attributes":{"iid":5,"state":"opened","action":"open","last_commit":{"id":"` + string(head) + `"}}}`)
	host := NewMockHost(t)
	host.EXPECT().IsPerson(ctx, ann.ID).Return(true, nil).Once()
	host.EXPECT().Role(ctx, shop, ann.ID).Return(gitlab.Developer, nil).Once()
	host.EXPECT().MergeRequest(ctx, shop, 5).Return(standing, nil).Once()

	iid, err := New(host, io.Discard, Options{}).AsksReview(ctx, payload, shop)

	require.NoError(t, err)
	assert.Equal(t, 5, iid)
}

func TestAsksReview_AnEventGitLabDoesNotBearOutIsNoReview(t *testing.T) {
	closed, pushedSince, panelRemoved := standing, standing, standing
	closed.Open = false
	pushedSince.Head = moved
	panelRemoved.Reviewers = []gitlab.Account{{ID: 8}}
	for name, tc := range map[string]struct {
		payload    []byte
		asksPanels bool
		now        gitlab.MergeRequest
	}{
		"closed since":                  {event(`"action":"open"`, ""), false, closed},
		"pushed to since":               {event(`"action":"update","oldrev":"f18e"`, ""), false, pushedSince},
		"Panel's review request undone": {event(`"action":"update"`, panelAdded), true, panelRemoved},
	} {
		t.Run(name, func(t *testing.T) {
			host := NewMockHost(t)
			if tc.asksPanels {
				host.EXPECT().User(ctx).Return(panel, nil).Once()
			}
			host.EXPECT().IsPerson(ctx, ann.ID).Return(true, nil).Once()
			host.EXPECT().Role(ctx, shop, ann.ID).Return(gitlab.Developer, nil).Once()
			host.EXPECT().MergeRequest(ctx, shop, 5).Return(tc.now, nil).Once()

			iid, err := New(host, io.Discard, Options{}).AsksReview(ctx, tc.payload, shop)

			require.NoError(t, err)
			assert.Zero(t, iid)
		})
	}
}
