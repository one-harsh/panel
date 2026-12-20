package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/terminal/internal/adapter"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	head      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mergeBase = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

var whole = []string{
	"--repository", "shop", "--head", head, "--merge-base", mergeBase, "--target", "main",
	"--description", "d", "--out", "o",
}

func TestParse_TheChangeIsHandedOverWhole(t *testing.T) {
	given, err := parse(append(whole, "--terminal", "--width", "72", "--background", "light", "--report", "r"), io.Discard)

	require.NoError(t, err)
	assert.Equal(t, adapter.Given{
		Change:      surfacev1.Change{Repository: "shop", Head: head, MergeBase: mergeBase, Target: "main"},
		Description: "d", Out: "o", Terminal: true, Width: 72, Report: "r",
	}, given)
}

func TestParse_ADarkBackgroundUnlessToldOtherwise(t *testing.T) {
	unsaid, err := parse(whole, io.Discard)
	require.NoError(t, err)
	dark, err := parse(append(whole, "--background", "dark"), io.Discard)
	require.NoError(t, err)

	assert.True(t, unsaid.Dark)
	assert.True(t, dark.Dark)
}

func TestParse_PlainAndWrappedAtAHundredColumnsUnlessToldOtherwise(t *testing.T) {
	given, err := parse(whole, io.Discard)

	require.NoError(t, err)
	assert.False(t, given.Terminal)
	assert.Equal(t, 100, given.Width)
	assert.Empty(t, given.Report)
}

func TestParse_RefusesAChangeHandedOverInPart(t *testing.T) {
	for i := 0; i < len(whole); i += 2 {
		partial := append(append([]string{}, whole[:i]...), whole[i+2:]...)
		_, err := parse(partial, io.Discard)
		assert.ErrorContains(t, err, whole[i]+" is required")
	}
}

func TestParse_RefusesWhatItCannotUse(t *testing.T) {
	_, err := parse(append(whole, "extra"), io.Discard)
	assert.ErrorContains(t, err, `unexpected argument "extra"`)

	_, err = parse(append(whole, "--width", "0"), io.Discard)
	assert.ErrorContains(t, err, "at least one column")

	_, err = parse(append(whole, "--background", "sepia"), io.Discard)
	assert.ErrorContains(t, err, "light or dark")

	_, err = parse(append(whole, "--unknown"), io.Discard)
	assert.Error(t, err)

	for _, revision := range []string{"--head", "--merge-base"} {
		for _, malformed := range []string{"HEAD", "abc1234", strings.Repeat("A", 40)} {
			_, err = parse(append(whole, revision, malformed), io.Discard)
			assert.ErrorContains(t, err, "full commit id", "%s %s", revision, malformed)
		}
	}
}

func TestParse_TakesACommitIdOfEitherLength(t *testing.T) {
	sha256 := strings.Repeat("c", 64)

	given, err := parse(append(whole, "--head", sha256), io.Discard)

	require.NoError(t, err)
	assert.Equal(t, surfacev1.Revision(sha256), given.Change.Head)
}

func TestRun_AnInputThatBreaksFailsWithItsReason(t *testing.T) {
	var errOut strings.Builder

	exit := run(context.Background(), whole, iotest.ErrReader(errors.New("pipe broke")), io.Discard, &errOut)

	assert.Equal(t, exitFailed, exit)
	assert.Contains(t, errOut.String(), "panel-terminal: ")
	assert.Contains(t, errOut.String(), "pipe broke")
}

func TestRun_HelpIsNoMisuse(t *testing.T) {
	var errOut strings.Builder

	exit := run(context.Background(), []string{"--help"}, strings.NewReader(""), io.Discard, &errOut)

	assert.Equal(t, 0, exit)
	assert.Contains(t, errOut.String(), "Usage")
}

func TestRun_MisuseIsSaidOnce(t *testing.T) {
	for name, args := range map[string][]string{
		"a flag it does not know": append(whole, "--unknown"),
		"a flag missing":          whole[2:],
	} {
		t.Run(name, func(t *testing.T) {
			var errOut strings.Builder

			exit := run(context.Background(), args, strings.NewReader(""), io.Discard, &errOut)

			assert.Equal(t, exitMisuse, exit)
			assert.LessOrEqual(t, strings.Count(errOut.String(), "panel-terminal: ")+strings.Count(errOut.String(), "flag provided but not defined"), 1, errOut.String())
		})
	}
}
