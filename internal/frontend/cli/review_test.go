package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/herald"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

var artifact = review.Artifact{Version: review.ArtifactVersion, Summary: "One unrounded amount."}

func publishing(t *testing.T) *MockPublisher {
	publisher := NewMockPublisher(t)
	publisher.EXPECT().Publish(mock.Anything, artifact).Return(nil).Once()
	return publisher
}

func TestRecord_PublishesWritesTheArtifactAndSaysWhereTheTranscriptIs(t *testing.T) {
	o := committed()
	o.artifact = filepath.Join(t.TempDir(), "review.json")
	var out bytes.Buffer

	err := record(t.Context(), artifact, publishing(t), o, "/var/lib/panel/t.jsonl", &out)

	require.NoError(t, err)
	assert.Equal(t, "\nTranscript: /var/lib/panel/t.jsonl\n", out.String())
	written, err := os.ReadFile(o.artifact)
	require.NoError(t, err)
	var decoded review.Artifact
	require.NoError(t, json.Unmarshal(written, &decoded))
	assert.Equal(t, artifact.Summary, decoded.Summary)
}

func TestRecord_AnOutdatedReviewStillNamesItsTranscript(t *testing.T) {
	publisher := NewMockPublisher(t)
	publisher.EXPECT().Publish(mock.Anything, artifact).Return(fmt.Errorf("publishing: %w", herald.ErrOutdated)).Once()
	var out bytes.Buffer

	err := record(t.Context(), artifact, publisher, committed(), "/var/lib/panel/t.jsonl", &out)

	assert.ErrorIs(t, err, herald.ErrOutdated)
	assert.Equal(t, "\nTranscript: /var/lib/panel/t.jsonl\n", out.String())
}

func TestExitFor_WhatTheRunnerSeesOfEachEnd(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		code int
		line string
	}{
		"a review recorded":  {nil, exitReviewed, ""},
		"an outdated review": {fmt.Errorf("herald: %w", herald.ErrOutdated), exitReviewed, outdatedNotice},
		"a misuse":           {misuse{errors.New("there is no \"trunk\"")}, exitMisuse, "panel: there is no \"trunk\""},
		"a failure":          {errors.New("herald: could not publish: the host failed"), exitNotDone, "panel: herald: could not publish: the host failed"},
		"published, but an action failed": {fmt.Errorf("herald: %w", &surfacev1.CouldNotPublish{Message: "check refused", Published: true}), exitNotDone,
			"panel: the review is published, but an action it called for, or keeping its record, failed: herald: could not publish: check refused"},
	} {
		t.Run(name, func(t *testing.T) {
			code, line := exitFor(tc.err)

			assert.Equal(t, tc.code, code)
			assert.Equal(t, tc.line, line)
		})
	}
}

func TestRecord_APublisherThatFailsIsAnError(t *testing.T) {
	publisher := NewMockPublisher(t)
	publisher.EXPECT().Publish(mock.Anything, artifact).Return(errors.New("the terminal is gone")).Once()

	err := record(t.Context(), artifact, publisher, committed(), "", &bytes.Buffer{})

	assert.ErrorContains(t, err, "the terminal is gone")
}

func TestRecord_AnArtifactThatCannotBeWrittenIsAnErrorAndNothingIsPublished(t *testing.T) {
	o := committed()
	o.artifact = filepath.Join(t.TempDir(), "missing", "review.json")

	err := record(t.Context(), artifact, NewMockPublisher(t), o, "", &bytes.Buffer{})

	assert.ErrorContains(t, err, "the artifact")
}

func TestRecord_TheArtifactIsItsOwnersAlone(t *testing.T) {
	o := committed()
	o.artifact = filepath.Join(t.TempDir(), "review.json")

	require.NoError(t, record(t.Context(), artifact, publishing(t), o, "", &bytes.Buffer{}))

	info, err := os.Stat(o.artifact)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestTranscriptName_SortsByTimeAndNamesTheCommit(t *testing.T) {
	started := time.Date(2026, 12, 10, 19, 4, 12, 0, time.FixedZone("PST", -8*60*60))

	assert.Equal(t, "20261211T030412Z-a4d73d6e1f2b-1796958252000000000.jsonl", transcriptName(started, head))
	assert.Equal(t, "20261211T030412Z-short-1796958252000000000.jsonl", transcriptName(started, "short"))
	assert.NotEqual(t, transcriptName(started, head), transcriptName(started.Add(time.Millisecond), head), "two reviews of one head in one second")
}
