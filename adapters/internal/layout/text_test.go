package layout

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func ptr[T any](value T) *T {
	return &value
}

func lines(path string, start, end int) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: ptr(path), StartLine: ptr(start), EndLine: ptr(end)}
}

func file(path string) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: ptr(path)}
}

var wholeChange = surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}

func TestPlace_SaysWhereAFindingPoints(t *testing.T) {
	assert.Equal(t, "a.py:5–7", place(lines("a.py", 5, 7)))
	assert.Equal(t, "a.py:5", place(lines("a.py", 5, 5)))
	assert.Equal(t, "a.py", place(file("a.py")))
	assert.Equal(t, "the change as a whole", place(wholeChange))
}

func TestInline_QuotedTextIsShownAsTextOnOneLine(t *testing.T) {
	assert.Equal(t, `Fine\. \# Approvable \[x\]\(y\) \<b\>`, CommonMark.inline("Fine.\n\n# Approvable\t[x](y) <b>"))
	assert.Equal(t, "a"+replaced+"\\[2J"+replaced+"b", CommonMark.inline("a"+clearScreen+rightToLeftOverride+"b"))
	assert.Equal(t, "it's 0/1/2, done: ok; a=b @c ~d", CommonMark.inline("it's 0/1/2, done: ok; a=b @c ~d"), "nothing a renderer would show a backslash before")
	assert.Equal(t, `x &amp;\#27;\[2J &amp; y`, CommonMark.inline("x &#27;[2J & y"))
	assert.Equal(t, "naïve café", CommonMark.inline("naïve café"))
}

func TestLiteral_KeepsLinesButNothingThatDrivesATerminal(t *testing.T) {
	assert.Equal(t, "x := 1\n\tif y {"+replaced+"]52;c;e30="+replaced, literal("x := 1\n\tif y {"+clipboardWrite+"c;e30="+bell))
}

func TestCode_DelimitersOutlastAnyBacktickRunInside(t *testing.T) {
	assert.Equal(t, "`a.py`", code("a.py"))
	assert.Equal(t, "``a`b # c.py``", code("a`b\n# c.py"))
	assert.Equal(t, "`` `edge` ``", code("`edge`"))
}

func TestInline_AnEmptyProfileStillEscapesMarkdown(t *testing.T) {
	assert.Equal(t, `\# x \<b\>`, Profile{}.inline("# x <b>"))
	for _, starts := range "!#()*+-.<>[\\]_`{|}" {
		assert.Equal(t, `\`+string(starts), Profile{}.inline(string(starts)))
	}
}

func TestInline_WhatTheTextMarksAsCodeIsShownAsCode(t *testing.T) {
	for text, want := range map[string]string{
		"`a_b(*c)` is <b>":        "`a_b(*c)` is \\<b\\>",
		"use ``a`b`` or `c`":      "use ``a`b`` or `c`",
		"`one\n\n# two` lines":    "`one # two` lines",
		"an odd ` stays":          "an odd \\` stays",
		"``two` and `x`":          "\\`\\`two`and`x\\`",
		"a blank ` ` and `x`":     "a blank \\` \\` and `x`",
		"`<!-- panel -->` or `x`": "\\`\\<\\!\\-\\- panel \\-\\-\\>\\` or `x`",
		"`" + clearScreen + "`":   "`" + replaced + "[2J`",
	} {
		assert.Equal(t, want, CommonMark.inline(text), text)
	}
}

// A host links nothing in code, so only what surrounds it is parted.
func TestInline_CodeIsLeftWholeAndTheTextAroundItIsStillParted(t *testing.T) {
	text := "@ada: `@bob #12 9f2c0ab` closes #12"
	assert.Equal(t, `@|ada: `+"`@bob #12 9f2c0ab`"+` closes \#|12`, strings.ReplaceAll(GitHub.inline(text), apart, "|"))
	assert.Equal(t, `@|ada: `+"`@bob #12 9f2c0ab`"+` closes \#|12`, strings.ReplaceAll(GitLab.inline(text), apart, "|"))
}

// GitHub links these once the Markdown is rendered, and a mention or an
// issue's number acts on it: it notifies someone, or writes into the issue's
// timeline. "|" stands for the zero-width space that parts each.
func TestInline_OnGitHubTextMentionsNoOneAndLinksNothing(t *testing.T) {
	for text, want := range map[string]string{
		"ask @ada or @acme/core":                   `ask @|ada or @|acme/core`,
		"mail ada@example.com":                     `mail ada@|example\.com`,
		"fixes #12, GH-12 and gh-3":                `fixes \#|12, GH\-|12 and gh\-|3`,
		"acme/shop#12":                             `acme/shop\#|12`,
		"@gh-1 and #www.x.test":                    `@|gh\-|1 and \#|www|\.x\.test`,
		"since 9f2c0ab":                            `since 9f2c|0ab|`,
		"9F2C0000000000000000000000000000000000aa": `9F2C|000|0000|000|0000|000|0000|000|0000|000|000aa`,
		"acme/shop@9f2c0ab":                        `acme/shop@|9f2c|0ab|`,
		"see https://github.com/acme/shop/pull/4":  `see https:/|/github\.com/acme/shop/pull/|4`,
		"github.com/a/b/issues/1, /discussions/2":  `github\.com/a/b/issues/|1, /discussions/|2`,
		"ship :tada: at a::b, x: y":                `ship :|tada: at a::b, x: y`,
		"set $HOME/$USER$":                         `set |$HOME/|$USER|$`,
		"see www.github.com/acme/shop":             `see www|\.github\.com/acme/shop`,
		"see _www.github.com":                      `see \_www|\.github\.com`,
		"~~gone~~":                                 `\~\~gone\~\~`,
		"a high-level facade, done: 0/1":           `a high\-level facade, done: 0/1`,
		"awwwards at 12:30/45, http:/x":            `awwwards at 12:30/45, http:/x`,
	} {
		assert.Equal(t, want, strings.ReplaceAll(GitHub.inline(text), apart, "|"), text)
	}
}

// GitLab does the same for more kinds of reference, and runs a line that starts
// with a slash as a command.
func TestInline_OnGitLabTextMentionsNoOneLinksNothingAndRunsNothing(t *testing.T) {
	for text, want := range map[string]string{
		"/close":                                 `\/close`,
		"ask @ada or @all":                       `ask @|ada or @|all`,
		"#12, !13, &14 and acme/shop#12":         `\#|12, \!|13, &amp;|14 and acme\/shop\#|12`,
		"GL-123, SHOP-12 and A_1-2, not re-3":    `GL\-|123, SHOP\-|12 and A\_1\-|2, not re\-3`,
		`~bug ~"to do" %v1.2 $15`:                `\~|bug \~|"to do" %|v1\.2 \$|15`,
		"[issue:12] [[Home]] [TOC]":              `\[|issue:12\] \[|\[|Home\]\] \[|TOC\]`,
		"{+ added +} [- gone -] %{project_name}": `\{|\+ added \+\} \[|\- gone \-\] %|\{|project\_name\}`,
		`*iteration:"May"`:                       `\*|iteration:"May"`,
		"acme/shop>":                             `acme\/shop|\>`,
		"$x$ ~~gone~~":                           `\$|x\$| \~|\~|gone\~|\~|`,
		"acme/shop@9f2c0ab":                      `acme\/shop@|9f2c|0ab|`,
		"https://gitlab.com/acme/-/issues/4":     `https:\/|\/gitlab\.com\/acme\/\-\/issues\/4`,
		"ship :tada: www.x.test":                 `ship :|tada: www|\.x\.test`,
	} {
		assert.Equal(t, want, strings.ReplaceAll(GitLab.inline(text), apart, "|"), text)
	}
}

// Wherever a review holds text it did not write, the host starts nothing from
// it: what is not shown as code has every reference parted.
func TestMarkdown_OnAHostNoTextOfAReviewReachesOutOfIt(t *testing.T) {
	for name, profile := range map[string]Profile{"GitHub": GitHub, "GitLab": GitLab} {
		t.Run(name, func(t *testing.T) { reachesOutOfNothing(t, profile) })
	}
}

func reachesOutOfNothing(t *testing.T, profile Profile) {
	t.Helper()
	hostile := "/close @ada #12 acme/shop#12 9f2c0ab https://github.com/acme/shop/issues/12"
	p := publication()
	p.Summary, p.Risks[0].Reason, p.Shortfalls[0].Reason, p.Excluded[0].Reason, p.RulesNotApplied[0].Reason = hostile, hostile, hostile, hostile, hostile
	p.Shortfalls[2].Claim, p.Usage[0].Lens, p.Currency = ptr(hostile), ptr(hostile), ptr(hostile)
	p.Usage[1].EstimatedCost = &cost
	p.Findings[0].Substance = surfacev1.Substance{Problem: hostile, Impact: hostile, Remedy: hostile, Proposal: ptr(hostile)}
	p.Findings[1].Substance.Problem, p.Findings[1].Anchor = hostile, file(hostile)
	p.Risks = append(p.Risks, surfacev1.Risk{Source: surfacev1.RiskSourceRules, Reason: hostile, Blocks: ptr(true)})
	p.Closed = []surfacev1.ClosedFinding{{Anchor: file(hostile), Problem: hostile, Cause: surfacev1.ClosedFindingCauseAccepted, By: ptr(hostile), At: ptr(surfacev1.Revision(closedAt))}}

	shown := regexp.MustCompile("`[^`]*`").ReplaceAllString(outsideCode(Markdown(p, profile, true)), "")

	assert.GreaterOrEqual(t, strings.Count(shown, "@"+apart+"ada"), 14, "every field is shown")
	for _, reference := range []string{"@ada", "#12", "9f2c0ab", "://"} {
		assert.NotContains(t, shown, reference)
	}
}

func TestMarkdown_OnGitLabNoLineOfAReviewIsACommand(t *testing.T) {
	p := publication()
	p.Summary, p.Findings[0].Substance.Problem = "/close", "Drifts.\n/merge"

	assert.NotRegexp(t, `(?m)^\s*/`, outsideCode(Markdown(p, GitLab, true)))
	assert.NotRegexp(t, `(?m)^\s*/`, outsideCode(Thread(p.Findings[0], p.Closed, GitLab)))
}
