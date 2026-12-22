package adapter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	head      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mergeBase = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

var change = surfacev1.Change{Repository: "shop", Head: head, MergeBase: mergeBase, Target: "main"}

func given(t *testing.T) Given {
	dir := t.TempDir()
	description := filepath.Join(dir, "description")
	require.NoError(t, os.WriteFile(description, []byte("Round every amount.\n\nTo the cent."), 0o600))
	return Given{Change: change, Description: description, Out: filepath.Join(dir, "out"), Width: 80}
}

func TestInitialize_AnswersOnlyForTheChangeItWasHanded(t *testing.T) {
	adapter := New(given(t), NewMockLayout(t))
	v1 := []surfacev1.Version{surfacev1.Version1}

	result, err := adapter.Initialize(context.Background(), surfacev1.InitializeParams{Versions: v1, Repository: "shop", Change: head})
	require.NoError(t, err)
	assert.Equal(t, surfacev1.InitializeResult{Version: surfacev1.Version1, Capabilities: surfacev1.Capabilities{}}, result)

	for name, params := range map[string]surfacev1.InitializeParams{
		"another repository": {Versions: v1, Repository: "other", Change: head},
		"another head":       {Versions: v1, Repository: "shop", Change: "f00"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := adapter.Initialize(context.Background(), params)
			var notOurs *surfacev1.NotThisAdapters
			assert.ErrorAs(t, err, &notOurs)
		})
	}

	_, err = adapter.Initialize(context.Background(), surfacev1.InitializeParams{Versions: []surfacev1.Version{"2.0"}, Repository: "shop", Change: head})
	var noVersion *surfacev1.NoSharedVersion
	assert.ErrorAs(t, err, &noVersion)
}

func TestInitialize_PicksTheHighestVersionItSharesWithPanel(t *testing.T) {
	adapter := New(given(t), NewMockLayout(t))
	for name, tc := range map[string]struct {
		offered []surfacev1.Version
		want    surfacev1.Version
	}{
		"both":          {[]surfacev1.Version{surfacev1.Version1, surfacev1.Version1_1}, surfacev1.Version1_1},
		"only 1.0":      {[]surfacev1.Version{surfacev1.Version1}, surfacev1.Version1},
		"1.1 and later": {[]surfacev1.Version{"1.2", surfacev1.Version1_1}, surfacev1.Version1_1},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := adapter.Initialize(context.Background(), surfacev1.InitializeParams{Versions: tc.offered, Repository: "shop", Change: head})

			require.NoError(t, err)
			assert.Equal(t, tc.want, result.Version)
		})
	}
}

func TestReadChange_IsTheChangeHandedOverWithItsDescriptionWhole(t *testing.T) {
	read, err := New(given(t), NewMockLayout(t)).ReadChange(context.Background())

	require.NoError(t, err)
	assert.Equal(t, surfacev1.ReadChangeResult{Change: change, Description: "Round every amount.\n\nTo the cent."}, read)
}

func TestReadChange_ADescriptionThatCannotBeReadIsAFailedRead(t *testing.T) {
	g := given(t)
	g.Description = filepath.Join(t.TempDir(), "missing")

	_, err := New(g, NewMockLayout(t)).ReadChange(context.Background())

	var failed *surfacev1.CouldNotRead
	assert.ErrorAs(t, err, &failed)
}

func TestStillStands_TheChangeAsHandedOverStands(t *testing.T) {
	stands, err := New(given(t), NewMockLayout(t)).StillStands(context.Background(), surfacev1.StillStandsParams{Change: change})

	require.NoError(t, err)
	assert.Equal(t, surfacev1.StillStandsResult{Stands: true, Now: &change}, stands)
}

func moved() map[string]surfacev1.Change {
	head, base, target := change, change, change
	head.Head = surfacev1.Revision(strings.Repeat("c", 40))
	base.MergeBase = surfacev1.Revision(strings.Repeat("c", 40))
	target.Target = "release"
	return map[string]surfacev1.Change{"another head": head, "another merge base": base, "another target": target}
}

func TestStillStands_AChangeNotHandedOverDoesNotStand(t *testing.T) {
	for name, other := range moved() {
		t.Run(name, func(t *testing.T) {
			stands, err := New(given(t), NewMockLayout(t)).StillStands(context.Background(), surfacev1.StillStandsParams{Change: other})

			require.NoError(t, err)
			assert.Equal(t, surfacev1.StillStandsResult{Stands: false}, stands)
		})
	}
}

func TestPublish_LaysTheReviewOutForTheTerminalAndAsMarkdownWhenAskedFor(t *testing.T) {
	review := surfacev1.Publication{Verdict: surfacev1.Verdict{Outcome: surfacev1.OutcomeApprovableClean}}
	for name, styled := range map[string]bool{"styled": true, "plain": false} {
		t.Run(name, func(t *testing.T) {
			g := given(t)
			g.Terminal, g.Dark = styled, true
			g.Report = filepath.Join(t.TempDir(), "report.md")
			layout := NewMockLayout(t)
			layout.EXPECT().Terminal(review, styled, true, 80).Return("laid out", nil)
			layout.EXPECT().Markdown(review, true).Return("# Approvable\n")

			published, err := New(g, layout).Publish(context.Background(), surfacev1.PublishParams{Change: change, Review: review})

			require.NoError(t, err)
			assert.Equal(t, surfacev1.PublishResult{Threads: []surfacev1.Placement{}}, published)
			assert.FileExists(t, g.Out)
			out, _ := os.ReadFile(g.Out)
			assert.Equal(t, "laid out", string(out))
			report, _ := os.ReadFile(g.Report)
			assert.Equal(t, "# Approvable\n", string(report))
		})
	}
}

func TestPublish_AReviewOfAnotherChangeIsNeverLaidOut(t *testing.T) {
	for name, other := range moved() {
		t.Run(name, func(t *testing.T) {
			g := given(t)
			g.Report = filepath.Join(t.TempDir(), "report.md")

			_, err := New(g, NewMockLayout(t)).Publish(context.Background(), surfacev1.PublishParams{Change: other})

			var failed *surfacev1.CouldNotPublish
			require.ErrorAs(t, err, &failed)
			assert.False(t, failed.Published)
			assert.False(t, failed.Retryable)
			assert.NoFileExists(t, g.Out)
			assert.NoFileExists(t, g.Report)
		})
	}
}

func TestPublish_NoMarkdownUnlessAskedFor(t *testing.T) {
	g := given(t)
	layout := NewMockLayout(t)
	layout.EXPECT().Terminal(surfacev1.Publication{}, false, false, 80).Return("laid out", nil)

	_, err := New(g, layout).Publish(context.Background(), surfacev1.PublishParams{Change: change})

	require.NoError(t, err)
}

func TestPublish_AFileNotWrittenIsPublicationFallingShort(t *testing.T) {
	unwritable := filepath.Join(t.TempDir(), "missing", "file")

	t.Run("the layout fails", func(t *testing.T) {
		layout := NewMockLayout(t)
		layout.EXPECT().Terminal(surfacev1.Publication{}, false, false, 80).Return("", errors.New("no renderer"))

		_, err := New(given(t), layout).Publish(context.Background(), surfacev1.PublishParams{Change: change})

		var failed *surfacev1.CouldNotPublish
		require.ErrorAs(t, err, &failed)
		assert.False(t, failed.Published)
	})
	t.Run("the terminal's report cannot be written", func(t *testing.T) {
		g := given(t)
		g.Out = unwritable
		layout := NewMockLayout(t)
		layout.EXPECT().Terminal(surfacev1.Publication{}, false, false, 80).Return("laid out", nil)

		_, err := New(g, layout).Publish(context.Background(), surfacev1.PublishParams{Change: change})

		var failed *surfacev1.CouldNotPublish
		require.ErrorAs(t, err, &failed)
		assert.False(t, failed.Published)
	})
	t.Run("only the Markdown cannot be written", func(t *testing.T) {
		g := given(t)
		g.Report = unwritable
		layout := NewMockLayout(t)
		layout.EXPECT().Terminal(surfacev1.Publication{}, false, false, 80).Return("laid out", nil)
		layout.EXPECT().Markdown(surfacev1.Publication{}, true).Return("# Approvable\n")

		_, err := New(g, layout).Publish(context.Background(), surfacev1.PublishParams{Change: change})

		var failed *surfacev1.CouldNotPublish
		require.ErrorAs(t, err, &failed)
		assert.False(t, failed.Published)
		assert.NoFileExists(t, g.Out, "nothing is visible when publishing fails")
	})
}
