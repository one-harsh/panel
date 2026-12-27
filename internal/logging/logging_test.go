package logging

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/one-harsh/context-logging/loggingtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/review"
)

func TestReview_IdentityBoundOnceReachesEveryLine(t *testing.T) {
	var out bytes.Buffer
	logger, err := New(Config{Output: &out, Version: "v1.2.3"})
	require.NoError(t, err)

	ctx := Bind(context.Background(), Review(review.Change{
		Repository: "acme/widgets",
		Standing:   review.Standing{Head: "h1", MergeBase: "m1", Target: "main"},
	})...)
	logger.WithContext(ctx).Info("review started")

	entry := loggingtest.LastEntryFromBytes(t, out.Bytes())
	assert.Equal(t, "panel", entry["service"])
	assert.Equal(t, "v1.2.3", entry["version"])
	assert.Equal(t, "acme/widgets", entry[KeyRepository])
	assert.Equal(t, "h1", entry[KeyHeadRevision])
	assert.Equal(t, "m1", entry[KeyMergeBase])
	assert.Equal(t, "main", entry[KeyTarget])
}

func TestNew_ALineNamesTheCodeThatLoggedIt(t *testing.T) {
	var out bytes.Buffer
	logger, err := New(Config{Output: &out})
	require.NoError(t, err)

	logger.Background().With(Turn(1)).Warn("review refused")

	assert.Contains(t, loggingtest.LastEntryFromBytes(t, out.Bytes())["caller"], "logging/logging_test.go:")
}

func TestFields_LandUnderPanelsKeys(t *testing.T) {
	var out bytes.Buffer
	logger, err := New(Config{Output: &out})
	require.NoError(t, err)

	logger.Background().Error("specialist failed",
		BaseRevision("b1"),
		Persona("specialist"),
		Lens(review.LensSecurity),
		Partition("p1"),
		Finding("f1"),
		Outcome(review.OutcomeIncomplete),
		Model("some-model"),
		GitCommand("diff"),
		Tool("read_file"),
		Turn(3),
		Problems(2),
		PreviousHead("h0"),
		Carried(4),
		Rule("copy_kept"),
		Duration(time.Second),
		Error(errors.New("budget exhausted")),
	)

	entry := loggingtest.LastEntryFromBytes(t, out.Bytes())
	assert.Equal(t, "b1", entry[KeyBaseRevision])
	assert.Equal(t, "specialist", entry[KeyPersona])
	assert.Equal(t, "security", entry[KeyLens])
	assert.Equal(t, "p1", entry[KeyPartition])
	assert.Equal(t, "f1", entry[KeyFinding])
	assert.Equal(t, "read_file", entry[KeyTool])
	assert.EqualValues(t, 3, entry[KeyTurn])
	assert.EqualValues(t, 2, entry[KeyProblems])
	assert.Equal(t, "h0", entry[KeyPreviousHead])
	assert.EqualValues(t, 4, entry[KeyCarried])
	assert.Equal(t, "copy_kept", entry[KeyRule])
	assert.Equal(t, "incomplete", entry[KeyOutcome])
	assert.Equal(t, "some-model", entry[KeyModel])
	assert.Equal(t, "diff", entry[KeyGitCommand])
	assert.Contains(t, entry, KeyDuration)
	assert.Equal(t, "budget exhausted", entry["error"])
}

func TestTokens_EachCountLandsUnderItsOwnKey(t *testing.T) {
	var out bytes.Buffer
	logger, err := New(Config{Output: &out})
	require.NoError(t, err)

	logger.Background().Info("model answered", Tokens(12, 4000, 300, 25)...)

	entry := loggingtest.LastEntryFromBytes(t, out.Bytes())
	assert.EqualValues(t, 12, entry[KeyInputTokens])
	assert.EqualValues(t, 4000, entry[KeyCachedTokens])
	assert.EqualValues(t, 300, entry[KeyCacheWriteTokens])
	assert.EqualValues(t, 25, entry[KeyOutputTokens])
}
