package rules

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/review"
)

const (
	correctness = review.LensCorrectness
	security    = review.LensSecurity
	intent      = review.LensIntentAndScope
	tests       = review.LensTests
)

func TestParse_AVersionAloneIsAFileOfDefaultRules(t *testing.T) {
	parsed, err := Parse([]byte("version: 1\n"))

	require.NoError(t, err)
	assert.Equal(t, Repository{Version: 1}, parsed)
}

func TestParse_ReadsWhatTheRepositoryWrote(t *testing.T) {
	parsed, err := Parse([]byte(`version: 1
lenses:
  off: [tests]
never_skip:
  - paths: ["auth/**", "api/*.go"]
    lenses: [security]
`))

	require.NoError(t, err)
	assert.Equal(t, Repository{
		Version:   1,
		Lenses:    RepositoryLenses{Off: []review.Lens{tests}},
		NeverSkip: []NeverSkip{{Paths: []string{"auth/**", "api/*.go"}, Lenses: []review.Lens{security}}},
	}, parsed)
}

// Rules that cannot be read exactly as written fail the review, so each of
// these must be refused, never read as some looser rule.
func TestParse_RefusesWhatItCannotReadExactly(t *testing.T) {
	cases := map[string]struct {
		file string
		says string
	}{
		"empty":                    {"", "the file holds no rules"},
		"only comments":            {"# Panel's rules\n", "the file holds no rules"},
		"only blank lines":         {"\n\n  \n", "the file holds no rules"},
		"no version":               {"lenses: {off: [tests]}\n", "version is required"},
		"a version it cannot read": {"version: 2\n", "version 2 is not one this Panel reads"},
		"a fractional version":     {"version: 1.2\n", `version is "1.2", not a whole number`},
		"a version written as 1.0": {"version: 1.0\n", `version is "1.0", not a whole number`},
		"a version in quotes":      {"version: \"1\"\n", `version is "1", not a whole number`},
		"a misspelt field":         {"version: 1\nnever_skips: []\n", "never_skips"},
		"a field only the operator sets": {
			"version: 1\nlenses: {released: [tests]}\n", "released",
		},
		"two documents":   {"version: 1\n---\nversion: 1\n", "more than one document"},
		"an unknown lens": {"version: 1\nlenses: {off: [style]}\n", `"style", which is not a lens`},
		"never_skip with no paths": {
			"version: 1\nnever_skip: [{lenses: [security]}]\n", "never_skip[0] names no paths",
		},
		"never_skip with no lenses": {
			"version: 1\nnever_skip: [{paths: [a/**]}]\n", "never_skip[0] names no lenses",
		},
		"never_skip on an unknown lens": {
			"version: 1\nnever_skip: [{paths: [a/**], lenses: [style]}]\n", `never_skip[0].lenses names "style"`,
		},
		"never_skip on a lens the file turns off": {
			"version: 1\nlenses: {off: [tests]}\nnever_skip: [{paths: [a/**], lenses: [tests]}]\n", "which lenses.off turns off",
		},
		"a negated pattern": {
			"version: 1\nnever_skip: [{paths: ['!a/**'], lenses: [security]}]\n", "cannot be negated",
		},
		"a malformed pattern": {
			"version: 1\nnever_skip: [{paths: ['a/[b'], lenses: [security]}]\n", "is not a valid pattern",
		},
		"not YAML": {"version: [1\n", "yaml"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(c.file))
			assert.ErrorContains(t, err, c.says)
		})
	}
}

func TestOperatorCheck(t *testing.T) {
	cases := map[string]struct {
		operator Operator
		says     string
	}{
		"nothing set": {Operator{}, ""},
		"a lens off and others released": {
			Operator{Lenses: OperatorLenses{Off: []review.Lens{intent}, Released: []review.Lens{tests, security}}}, "",
		},
		"an unknown lens off":      {Operator{Lenses: OperatorLenses{Off: []review.Lens{"style"}}}, "lenses.off names \"style\""},
		"an unknown lens released": {Operator{Lenses: OperatorLenses{Released: []review.Lens{"style"}}}, "lenses.released names \"style\""},
		"every lens off": {
			Operator{Lenses: OperatorLenses{Off: []review.Lens{correctness, security, intent, tests}}}, "turns off every lens",
		},
		"never_skip on an unknown lens": {
			Operator{NeverSkip: []NeverSkip{{Paths: []string{"a/**"}, Lenses: []review.Lens{"style"}}}}, `never_skip[0].lenses names "style"`,
		},
		"never_skip on a lens it turns off": {
			Operator{Lenses: OperatorLenses{Off: []review.Lens{tests}}, NeverSkip: []NeverSkip{{Paths: []string{"a/**"}, Lenses: []review.Lens{tests}}}},
			"which lenses.off turns off",
		},
		"a bad pattern": {
			Operator{NeverSkip: []NeverSkip{{Paths: []string{"/a"}, Lenses: []review.Lens{tests}}}}, "already anchored",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := c.operator.Check()
			if c.says == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, c.says)
		})
	}
}

func notApplied(rule, reason string) review.RuleNotApplied {
	return review.RuleNotApplied{File: ".panel.yaml", Rule: rule, Reason: reason}
}

// A repository never loosens a mandatory rule: every way it can ask to turn a
// lens off, against every way the operator can have left it.
func TestMerge_ARepositoryTurnsOffOnlyWhatTheOperatorReleased(t *testing.T) {
	cases := map[string]struct {
		operator   Operator
		repository Repository
		lenses     []review.Lens
		neverSkip  []NeverSkip
		notApplied []review.RuleNotApplied
	}{
		"neither says anything": {
			lenses: []review.Lens{correctness, security, intent, tests},
		},
		"the operator turns a lens off": {
			operator: Operator{Lenses: OperatorLenses{Off: []review.Lens{intent}}},
			lenses:   []review.Lens{correctness, security, tests},
		},
		"the repository turns off a released lens": {
			operator:   Operator{Lenses: OperatorLenses{Released: []review.Lens{tests}}},
			repository: Repository{Lenses: RepositoryLenses{Off: []review.Lens{tests}}},
			lenses:     []review.Lens{correctness, security, intent},
		},
		"the repository's ask is refused, and both sides never skip a lens": {
			operator: Operator{
				Lenses:    OperatorLenses{Released: []review.Lens{tests}},
				NeverSkip: []NeverSkip{{Paths: []string{"billing/**"}, Lenses: []review.Lens{correctness}}},
			},
			repository: Repository{
				Lenses:    RepositoryLenses{Off: []review.Lens{security}},
				NeverSkip: []NeverSkip{{Paths: []string{"auth/**"}, Lenses: []review.Lens{tests}}},
			},
			lenses: []review.Lens{correctness, security, intent, tests},
			neverSkip: []NeverSkip{
				{Paths: []string{"billing/**"}, Lenses: []review.Lens{correctness}},
				{Paths: []string{"auth/**"}, Lenses: []review.Lens{tests}},
			},
			notApplied: []review.RuleNotApplied{notApplied("lenses.off: security", "the operator has not released the security lens, so it examines every change")},
		},
		"the repository turns off a lens not released": {
			operator:   Operator{Lenses: OperatorLenses{Released: []review.Lens{tests}}},
			repository: Repository{Lenses: RepositoryLenses{Off: []review.Lens{security}}},
			lenses:     []review.Lens{correctness, security, intent, tests},
			notApplied: []review.RuleNotApplied{notApplied("lenses.off: security", "the operator has not released the security lens, so it examines every change")},
		},
		"the repository turns off a lens the operator already turned off": {
			operator:   Operator{Lenses: OperatorLenses{Off: []review.Lens{tests}}},
			repository: Repository{Lenses: RepositoryLenses{Off: []review.Lens{tests}}},
			lenses:     []review.Lens{correctness, security, intent},
		},
		"the repository turns off a released lens the operator never skips somewhere": {
			operator: Operator{
				Lenses:    OperatorLenses{Released: []review.Lens{tests}},
				NeverSkip: []NeverSkip{{Paths: []string{"billing/**"}, Lenses: []review.Lens{tests}}},
			},
			repository: Repository{Lenses: RepositoryLenses{Off: []review.Lens{tests}}},
			lenses:     []review.Lens{correctness, security, intent, tests},
			neverSkip:  []NeverSkip{{Paths: []string{"billing/**"}, Lenses: []review.Lens{tests}}},
			notApplied: []review.RuleNotApplied{notApplied("lenses.off: tests", "the operator's rules never skip tests on billing/**")},
		},
		"the repository would turn off the last lens": {
			operator: Operator{Lenses: OperatorLenses{
				Off: []review.Lens{correctness, security}, Released: []review.Lens{intent, tests},
			}},
			repository: Repository{Lenses: RepositoryLenses{Off: []review.Lens{intent, tests}}},
			lenses:     []review.Lens{intent, tests},
			notApplied: []review.RuleNotApplied{
				notApplied("lenses.off: intent_and_scope", "it would leave no lens to examine the change"),
				notApplied("lenses.off: tests", "it would leave no lens to examine the change"),
			},
		},
		"the repository names a lens twice": {
			operator:   Operator{Lenses: OperatorLenses{Released: []review.Lens{tests}}},
			repository: Repository{Lenses: RepositoryLenses{Off: []review.Lens{tests, tests}}},
			lenses:     []review.Lens{correctness, security, intent},
		},
		"the repository names a refused lens twice": {
			repository: Repository{Lenses: RepositoryLenses{Off: []review.Lens{security, security}}},
			lenses:     []review.Lens{correctness, security, intent, tests},
			notApplied: []review.RuleNotApplied{notApplied("lenses.off: security", "the operator has not released the security lens, so it examines every change")},
		},
		"the repository turns off a lens neither released nor skippable": {
			operator:   Operator{NeverSkip: []NeverSkip{{Paths: []string{"billing/**"}, Lenses: []review.Lens{tests}}}},
			repository: Repository{Lenses: RepositoryLenses{Off: []review.Lens{tests}}},
			lenses:     []review.Lens{correctness, security, intent, tests},
			neverSkip:  []NeverSkip{{Paths: []string{"billing/**"}, Lenses: []review.Lens{tests}}},
			notApplied: []review.RuleNotApplied{notApplied("lenses.off: tests", "the operator has not released the tests lens, so it examines every change")},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			merged := Merge(c.operator, c.repository)

			assert.Equal(t, c.lenses, merged.Lenses)
			assert.Equal(t, c.neverSkip, merged.NeverSkip)
			assert.Equal(t, c.notApplied, merged.NotApplied)
		})
	}
}

func TestMerge_LensesNeverSkippedAddUp(t *testing.T) {
	operator := Operator{NeverSkip: []NeverSkip{{Paths: []string{"billing/**"}, Lenses: []review.Lens{correctness}}}}
	repository := Repository{NeverSkip: []NeverSkip{{Paths: []string{"auth/**"}, Lenses: []review.Lens{security, tests}}}}

	merged := Merge(operator, repository)

	assert.Equal(t, []NeverSkip{
		{Paths: []string{"billing/**"}, Lenses: []review.Lens{correctness}},
		{Paths: []string{"auth/**"}, Lenses: []review.Lens{security, tests}},
	}, merged.NeverSkip)
	assert.Empty(t, merged.NotApplied)
}

func TestMerge_ARepositoryCannotKeepOnALensTheOperatorTurnedOff(t *testing.T) {
	operator := Operator{Lenses: OperatorLenses{Off: []review.Lens{tests}}}
	repository := Repository{NeverSkip: []NeverSkip{
		{Paths: []string{"auth/**", "api/**"}, Lenses: []review.Lens{security, tests}},
		{Paths: []string{"jobs/**"}, Lenses: []review.Lens{tests}},
	}}

	merged := Merge(operator, repository)

	assert.Equal(t, []NeverSkip{{Paths: []string{"auth/**", "api/**"}, Lenses: []review.Lens{security}}}, merged.NeverSkip)
	assert.Equal(t, []review.RuleNotApplied{
		notApplied("never_skip: tests on auth/**, api/**", "the operator's rules turn the tests lens off"),
		notApplied("never_skip: tests on jobs/**", "the operator's rules turn the tests lens off"),
	}, merged.NotApplied)
}

func TestMerge_AnAskWrittenTwiceIsRefusedOnce(t *testing.T) {
	operator := Operator{Lenses: OperatorLenses{Off: []review.Lens{tests}}}
	repository := Repository{NeverSkip: []NeverSkip{
		{Paths: []string{"jobs/**"}, Lenses: []review.Lens{tests, tests}},
		{Paths: []string{"jobs/**"}, Lenses: []review.Lens{tests}},
	}}

	merged := Merge(operator, repository)

	assert.Equal(t, []review.RuleNotApplied{
		notApplied("never_skip: tests on jobs/**", "the operator's rules turn the tests lens off"),
	}, merged.NotApplied)
}

func TestForbidsSkip(t *testing.T) {
	rules := Rules{NeverSkip: []NeverSkip{
		{Paths: []string{"auth/**"}, Lenses: []review.Lens{security}},
		{Paths: []string{"**/*.sql", "billing/*.py"}, Lenses: []review.Lens{correctness, security}},
	}}
	cases := []struct {
		lens    review.Lens
		path    string
		pattern string
	}{
		{security, "auth/login.go", "auth/**"},
		{security, "auth/sso/saml.go", "auth/**"},
		{correctness, "auth/login.go", ""},
		{correctness, "db/migrations/001.sql", "**/*.sql"},
		{correctness, "schema.sql", "**/*.sql"},
		{correctness, "billing/invoice.py", "billing/*.py"},
		{correctness, "billing/tax/vat.py", ""},
		{tests, "auth/login.go", ""},
		{security, "authz/policy.go", ""},
	}
	for _, c := range cases {
		pattern, forbidden := rules.ForbidsSkip(c.lens, c.path)
		assert.Equal(t, c.pattern, pattern, "%s on %s", c.lens, c.path)
		assert.Equal(t, c.pattern != "", forbidden, "%s on %s", c.lens, c.path)
	}
}

func TestDefault(t *testing.T) {
	assert.True(t, Merge(Operator{}, Repository{}).Default())
	refused := Merge(Operator{}, Repository{Lenses: RepositoryLenses{Off: []review.Lens{tests}}})
	assert.True(t, refused.Default(), "a refused ask leaves the rules the operator's own")
	assert.Empty(t, refused.Off())
	assert.False(t, Merge(Operator{Lenses: OperatorLenses{Off: []review.Lens{tests}}}, Repository{}).Default())
	assert.False(t, Merge(Operator{NeverSkip: []NeverSkip{{Paths: []string{"a/**"}, Lenses: []review.Lens{tests}}}}, Repository{}).Default())
}

func TestOff(t *testing.T) {
	assert.Empty(t, Rules{Lenses: []review.Lens{correctness, security, intent, tests}}.Off())
	assert.Equal(t, []review.Lens{security, tests}, Rules{Lenses: []review.Lens{correctness, intent}}.Off())
}
