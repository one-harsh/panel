package cli

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/settings"
)

func TestRun_TheVersionOrAMistakenCommand(t *testing.T) {
	for name, tc := range map[string]struct {
		args   []string
		code   int
		stdout string
		stderr string
	}{
		"the version":            {[]string{"--version"}, exitReviewed, "panel v1.2.3\n", ""},
		"no command":             {nil, exitMisuse, "", "panel: no command given; try panel review\n"},
		"an unknown command":     {[]string{"approve"}, exitMisuse, "", "panel: \"approve\" is not a command; try panel review\n"},
		"an unknown flag":        {[]string{"--colour"}, exitMisuse, "", "flag provided but not defined: -colour"},
		"an unknown review flag": {[]string{"review", "--colour"}, exitMisuse, "", "flag provided but not defined: -colour"},
		"an unknown answer flag": {[]string{"answer", "--target", "main"}, exitMisuse, "", "flag provided but not defined: -target"},
		"an empty surface":       {[]string{"review", "--surface="}, exitMisuse, "", `invalid value "" for flag -surface: names a surface from the operator's settings`},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run("v1.2.3", tc.args, &stdout, &stderr)

			assert.Equal(t, tc.code, code)
			assert.Equal(t, tc.stdout, stdout.String())
			assert.Contains(t, stderr.String(), tc.stderr)
		})
	}
}

func TestValidate_WhatAReviewCannotBeAskedFor(t *testing.T) {
	local := options{given: map[string]bool{}}
	onSurface := options{surface: "github", repository: "a/b", change: "1", given: map[string]bool{"surface": true, "repository": true, "change": true}}
	with := func(o options, change func(*options)) options {
		o.given = maps.Clone(o.given)
		change(&o)
		return o
	}
	operator := settings.Settings{Surfaces: map[settings.SurfaceName]settings.Surface{"github": {}, "bare": {Environment: []string{"PANEL_TEST_NOT_SET"}}}}
	for name, tc := range map[string]struct {
		options options
		want    string
	}{
		"two heads":             {with(local, func(o *options) { o.heads = []string{"a", "b"} }), "review one head at a time"},
		"a flag after the head": {with(local, func(o *options) { o.heads = []string{"a", "--target", "main"} }), `flags go before the head, so "--target" was read as a second head`},
		"a host's name with no surface": {with(local, func(o *options) { o.given["change"] = true }),
			"--change goes with a change on a surface; name the surface with --surface"},
		"a surface and a local target": {with(onSurface, func(o *options) { o.given["target"] = true }),
			"--target names a change from local revisions; with --surface, the surface names the change"},
		"a surface and a report": {with(onSurface, func(o *options) { o.given["report"] = true }),
			"--report writes the review the terminal shows; with --surface, the review is published to the surface"},
		"a surface and a previous review": {with(onSurface, func(o *options) { o.given["previous"] = true }),
			"--previous hands in the previous review of a local change; with --surface, the surface keeps the change's reviews"},
		"a surface and a head": {with(onSurface, func(o *options) { o.heads = []string{"HEAD"} }),
			"a head names a change from local revisions; with --surface, the surface names the change"},
		"a surface with no change named": {with(onSurface, func(o *options) { o.change = "" }), "--surface needs --repository and --change"},
		"a surface the settings do not name": {with(onSurface, func(o *options) { o.surface = "gitlab" }),
			`the operator's settings name no surface "gitlab"`},
		"a surface given a variable that is not set": {with(onSurface, func(o *options) { o.surface = "bare" }),
			"surfaces.bare.environment lists PANEL_TEST_NOT_SET, which is not set"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorContains(t, tc.options.validate(operator), tc.want)
		})
	}
	assert.NoError(t, with(local, func(o *options) { o.heads = []string{"feature"} }).validate(operator))
	assert.NoError(t, with(local, func(o *options) { o.given["previous"] = true }).validate(operator))
	assert.NoError(t, onSurface.validate(operator))
}

func TestValidateAnswer_NeedsTheQuestionAndWhereItIs(t *testing.T) {
	operator := settings.Settings{Surfaces: map[settings.SurfaceName]settings.Surface{"github": {}}}
	asked := options{surface: "github", repository: "a/b", change: "1", message: "7"}
	assert.NoError(t, asked.validateAnswer(operator))
	for want, change := range map[string]func(*options){
		"panel answer needs --surface, --repository, --change and --message": func(o *options) { o.message = "" },
		`panel answer takes flags alone, not "feature"`:                      func(o *options) { o.heads = []string{"feature"} },
		`the operator's settings name no surface "gitlab"`:                   func(o *options) { o.surface = "gitlab" },
	} {
		o := asked
		change(&o)
		assert.ErrorContains(t, o.validateAnswer(operator), want)
	}
}

func TestIsTerminal_ABufferIsNotOne(t *testing.T) {
	assert.False(t, isTerminal(&bytes.Buffer{}))
	file, err := os.CreateTemp(t.TempDir(), "out")
	assert.NoError(t, err)
	assert.False(t, isTerminal(file))
}

func TestRun_HelpSaysWhatEachExitStatusMeans(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"review", "--help"}} {
		var stderr bytes.Buffer

		code := Run("v1.2.3", args, &bytes.Buffer{}, &stderr)

		assert.Equal(t, exitReviewed, code, args)
		assert.Contains(t, stderr.String(), "usage: panel review [flags] [head]")
		assert.Contains(t, stderr.String(), "Exit status: 0 when a review was recorded, whatever its verdict, and published unless its change moved while it was reviewed; 1 when nothing was reviewed, or publishing it failed; 2 when the command was misused.")
	}
}

func TestParseReview_NamesThePreviousReview(t *testing.T) {
	o, err := parseReview([]string{"--previous", "review.json"}, &bytes.Buffer{})

	assert.NoError(t, err)
	assert.Equal(t, "review.json", o.previous)
	assert.True(t, o.given["previous"])
}

// What Panel cannot read is never taken as absent: a previous review that is
// missing or is no artifact is the command's misuse, said before anything is
// reviewed.
func TestReadPrevious_WhatCannotBeReadIsMisuse(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "broken.json")
	assert.NoError(t, os.WriteFile(broken, []byte(`{"version":`), 0o600))
	for name, tc := range map[string]struct {
		file string
		want string
	}{
		"a missing file":  {filepath.Join(dir, "missing.json"), "the previous review: open " + filepath.Join(dir, "missing.json")},
		"not an artifact": {broken, "the previous review, " + broken + ", is not an artifact: "},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readPrevious(tc.file)

			assert.ErrorAs(t, err, &misuse{})
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestReadPrevious_NoneNamedIsNone(t *testing.T) {
	previous, err := readPrevious("")

	assert.NoError(t, err)
	assert.Nil(t, previous)
}

func TestReadPrevious_ReadsTheArtifactAsWritten(t *testing.T) {
	file := filepath.Join(t.TempDir(), "review.json")
	assert.NoError(t, os.WriteFile(file, []byte(`{"version":1,"change":{"repository":"orders","standing":{"head":"h","merge_base":"m","target":"main"}},`+
		`"findings":[{"id":"h-p1-tests-1","lens":"tests","severity":"advisory","anchor":{"kind":"change"},"closure":{"cause":"fixed","at":"h2"}}]}`), 0o600))

	previous, err := readPrevious(file)

	assert.NoError(t, err)
	assert.Equal(t, review.Standing{Head: "h", MergeBase: "m", Target: "main"}, previous.Change.Standing)
	assert.Equal(t, []review.Finding{{ID: "h-p1-tests-1", Lens: review.LensTests, Severity: review.SeverityAdvisory,
		Anchor: review.Anchor{Kind: review.AnchorChange}, Closure: &review.Closure{Cause: review.ClosureFixed, At: "h2"}}}, previous.Findings)
}
