package cli

import (
	"bytes"
	"maps"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"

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
	operator := settings.Settings{Surfaces: map[settings.SurfaceName]settings.Surface{"github": {}}}
	for name, tc := range map[string]struct {
		options options
		want    string
	}{
		"two heads":             {with(local, func(o *options) { o.heads = []string{"a", "b"} }), "review one head at a time"},
		"a flag after the head": {with(local, func(o *options) { o.heads = []string{"a", "--target", "main"} }), `flags go before the head, so "--target" was read as a second head`},
		"a host's name with no surface": {with(local, func(o *options) { o.given["change"] = true }),
			"--change names the change on a surface; name the surface with --surface"},
		"a surface and a local target": {with(onSurface, func(o *options) { o.given["target"] = true }),
			"--target names a change from local revisions; with --surface, the surface names the change"},
		"a surface and a report": {with(onSurface, func(o *options) { o.given["report"] = true }),
			"--report writes the review the terminal shows; with --surface, the review is published to the surface"},
		"a surface and a head": {with(onSurface, func(o *options) { o.heads = []string{"HEAD"} }),
			"a head names a change from local revisions; with --surface, the surface names the change"},
		"a surface with no change named": {with(onSurface, func(o *options) { o.change = "" }), "--surface needs --repository and --change"},
		"a surface the settings do not name": {with(onSurface, func(o *options) { o.surface = "gitlab" }),
			`the operator's settings name no surface "gitlab"`},
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorContains(t, tc.options.validate(operator), tc.want)
		})
	}
	assert.NoError(t, with(local, func(o *options) { o.heads = []string{"feature"} }).validate(operator))
	assert.NoError(t, onSurface.validate(operator))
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
