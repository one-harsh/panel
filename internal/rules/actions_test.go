package rules

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/review"
)

const (
	repositoryUndecidedActing = "the operator has not let this repository decide whether Panel acts on a review's verdict"
	guestUndecidedActing      = "the operator has not let guests decide whether Panel acts on a review's verdict"
	guestUndecidedRequest     = "the operator has not let guests decide whether Panel requests changes"
	guestNotActing            = "this guest's rules do not turn acting on, and for a guest requesting changes follows acting"
	mandatoryOn               = "the operator's rules make requesting changes on, which a repository cannot change"
	mandatoryOff              = "the operator's rules make requesting changes off, which a repository cannot change"
)

func refusal(rule, reason string) review.RuleNotApplied {
	return review.RuleNotApplied{File: File, Rule: rule, Reason: reason}
}

func TestParse_ReadsWhatTheRepositoryAsksPanelToActOn(t *testing.T) {
	no := false

	parsed, err := Parse([]byte("version: 1\nacting: on\nrequest_changes: false\n"))

	require.NoError(t, err)
	assert.Equal(t, Repository{Version: 1, Acting: ActingOn, RequestChanges: &no}, parsed)
}

func TestParse_RefusesAnAskItCannotRead(t *testing.T) {
	for name, tc := range map[string]struct{ file, says string }{
		"acting the operator decides":          {"version: 1\nacting: repository\n", `acting is on or off, not "repository"`},
		"acting as a word it does not know":    {"version: 1\nacting: sometimes\n", `acting is on or off, not "sometimes"`},
		"acting as true or false":              {"version: 1\nacting: true\n", `acting is on or off, not "true"`},
		"requesting changes as a word":         {"version: 1\nrequest_changes: sometimes\n", `found text "sometimes", which this field does not take`},
		"the operator's own switch":            {"version: 1\nrequest_changes: {enabled: false}\n", "found a mapping, which this field does not take"},
		"how the operator enables it":          {"version: 1\napproval: {enabled_by: repository}\n", `field "approval" not found`},
		"guests, which only the operator sets": {"version: 1\nguests: {acting: on}\n", `field "guests" not found`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.file))

			assert.ErrorContains(t, err, tc.says)
		})
	}
}

// Acting is approving an approvable change and failing the check on a blocked
// one: the operator's value for the repository, or for guests, decides, and
// the repository's own ask counts only where that value is repository.
func TestEnabled_ActingFollowsTheOperatorAndTheRepositoryOnlyWhereTheOperatorLetsIt(t *testing.T) {
	for name, tc := range map[string]struct {
		operator Acting
		guest    bool
		asks     Acting
		acting   bool
		refused  []review.RuleNotApplied
	}{
		"configured, off, no ask":              {ActingOff, false, "", false, nil},
		"configured, off, asks on":             {ActingOff, false, ActingOn, false, []review.RuleNotApplied{refusal("acting: on", repositoryUndecidedActing)}},
		"configured, off, asks off":            {ActingOff, false, ActingOff, false, []review.RuleNotApplied{refusal("acting: off", repositoryUndecidedActing)}},
		"configured, on, no ask":               {ActingOn, false, "", true, nil},
		"configured, on, asks on":              {ActingOn, false, ActingOn, true, []review.RuleNotApplied{refusal("acting: on", repositoryUndecidedActing)}},
		"configured, on, asks off":             {ActingOn, false, ActingOff, true, []review.RuleNotApplied{refusal("acting: off", repositoryUndecidedActing)}},
		"configured, repository, no ask":       {ActingRepository, false, "", false, nil},
		"configured, repository, asks on":      {ActingRepository, false, ActingOn, true, nil},
		"configured, repository, asks off":     {ActingRepository, false, ActingOff, false, nil},
		"guest, off, no ask":                   {ActingOff, true, "", false, nil},
		"guest, off, asks on":                  {ActingOff, true, ActingOn, false, []review.RuleNotApplied{refusal("acting: on", guestUndecidedActing)}},
		"guest, off, asks off":                 {ActingOff, true, ActingOff, false, []review.RuleNotApplied{refusal("acting: off", guestUndecidedActing)}},
		"guest, on, no ask":                    {ActingOn, true, "", true, nil},
		"guest, on, asks on":                   {ActingOn, true, ActingOn, true, []review.RuleNotApplied{refusal("acting: on", guestUndecidedActing)}},
		"guest, on, asks off":                  {ActingOn, true, ActingOff, true, []review.RuleNotApplied{refusal("acting: off", guestUndecidedActing)}},
		"guest, repository, no ask":            {ActingRepository, true, "", false, nil},
		"guest, repository, asks on":           {ActingRepository, true, ActingOn, true, nil},
		"guest, repository, asks off":          {ActingRepository, true, ActingOff, false, nil},
		"an operator value never set, no ask":  {"", false, "", false, nil},
		"an operator value never set, asks on": {"", false, ActingOn, false, []review.RuleNotApplied{refusal("acting: on", repositoryUndecidedActing)}},
	} {
		t.Run(name, func(t *testing.T) {
			enabled, refused := Enabled(Operator{}, Enablement{Acting: tc.operator, Guest: tc.guest}, Repository{Version: 1, Acting: tc.asks})

			assert.Equal(t, tc.acting, enabled.Acting)
			assert.Equal(t, tc.refused, refused)
		})
	}
}

// For a repository the operator configured, requesting changes on a blocked
// verdict is a review rule, on by default and tunable, whatever acting is.
func TestEnabled_AConfiguredRepositoryRequestsChangesAsTheRuleAndItsOwnAskDecide(t *testing.T) {
	yes, no := true, false
	for name, tc := range map[string]struct {
		rule    RequestChanges
		asks    *bool
		enabled bool
		refused []review.RuleNotApplied
	}{
		"by default":                         {RequestChanges{}, nil, true, nil},
		"by default, asked off":              {RequestChanges{}, &no, false, nil},
		"by default, asked on":               {RequestChanges{}, &yes, true, nil},
		"off and tunable":                    {RequestChanges{Enabled: &no}, nil, false, nil},
		"off and tunable, asked on":          {RequestChanges{Enabled: &no}, &yes, true, nil},
		"off and tunable, asked off":         {RequestChanges{Enabled: &no}, &no, false, nil},
		"mandatory":                          {RequestChanges{Tunable: &no}, nil, true, nil},
		"mandatory, asked off":               {RequestChanges{Tunable: &no}, &no, true, []review.RuleNotApplied{refusal("request_changes: false", mandatoryOn)}},
		"mandatory, asked on":                {RequestChanges{Tunable: &no}, &yes, true, []review.RuleNotApplied{refusal("request_changes: true", mandatoryOn)}},
		"mandatory off":                      {RequestChanges{Enabled: &no, Tunable: &no}, nil, false, nil},
		"mandatory off, asked on":            {RequestChanges{Enabled: &no, Tunable: &no}, &yes, false, []review.RuleNotApplied{refusal("request_changes: true", mandatoryOff)}},
		"mandatory off, asked off":           {RequestChanges{Enabled: &no, Tunable: &no}, &no, false, []review.RuleNotApplied{refusal("request_changes: false", mandatoryOff)}},
		"on and tunable, written out, asked": {RequestChanges{Enabled: &yes, Tunable: &yes}, &no, false, nil},
	} {
		for _, acting := range []Acting{ActingOff, ActingOn, ActingRepository} {
			t.Run(name+", acting "+string(acting), func(t *testing.T) {
				enabled, refused := Enabled(Operator{RequestChanges: tc.rule}, Enablement{Acting: acting}, Repository{Version: 1, RequestChanges: tc.asks})

				assert.Equal(t, tc.enabled, enabled.RequestChanges)
				assert.Equal(t, tc.refused, refused)
			})
		}
	}
}

// A guest is acted on not at all by default, not even by requesting changes;
// its own asks count only where the operator lets guests decide.
func TestEnabled_AGuestRequestsChangesOnlyWhereItsVerdictIsActedOn(t *testing.T) {
	yes, no := true, false
	for name, tc := range map[string]struct {
		rule     RequestChanges
		operator Acting
		acting   Acting
		asks     *bool
		want     review.EnabledActions
		refused  []review.RuleNotApplied
	}{
		"off, no ask":    {RequestChanges{}, ActingOff, "", nil, review.EnabledActions{}, nil},
		"off, asked on":  {RequestChanges{}, ActingOff, "", &yes, review.EnabledActions{}, []review.RuleNotApplied{refusal("request_changes: true", guestUndecidedRequest)}},
		"off, asked off": {RequestChanges{}, ActingOff, "", &no, review.EnabledActions{}, []review.RuleNotApplied{refusal("request_changes: false", guestUndecidedRequest)}},
		"off, asking for everything": {RequestChanges{}, ActingOff, ActingOn, &yes, review.EnabledActions{}, []review.RuleNotApplied{
			refusal("acting: on", guestUndecidedActing), refusal("request_changes: true", guestUndecidedRequest),
		}},
		"on, no ask":       {RequestChanges{}, ActingOn, "", nil, review.EnabledActions{Acting: true, RequestChanges: true}, nil},
		"on, asked on":     {RequestChanges{}, ActingOn, "", &yes, review.EnabledActions{Acting: true, RequestChanges: true}, []review.RuleNotApplied{refusal("request_changes: true", guestUndecidedRequest)}},
		"on, asked off":    {RequestChanges{}, ActingOn, "", &no, review.EnabledActions{Acting: true, RequestChanges: true}, []review.RuleNotApplied{refusal("request_changes: false", guestUndecidedRequest)}},
		"on, the rule off": {RequestChanges{Enabled: &no}, ActingOn, "", nil, review.EnabledActions{Acting: true}, nil},
		"on, the rule off, asked on": {RequestChanges{Enabled: &no}, ActingOn, "", &yes, review.EnabledActions{Acting: true}, []review.RuleNotApplied{
			refusal("request_changes: true", guestUndecidedRequest),
		}},
		"repository, no ask":                {RequestChanges{}, ActingRepository, "", nil, review.EnabledActions{}, nil},
		"repository, asks off, no ask":      {RequestChanges{}, ActingRepository, ActingOff, nil, review.EnabledActions{}, nil},
		"repository, not acting, asked on":  {RequestChanges{}, ActingRepository, "", &yes, review.EnabledActions{}, []review.RuleNotApplied{refusal("request_changes: true", guestNotActing)}},
		"repository, asks off, asked on":    {RequestChanges{}, ActingRepository, ActingOff, &yes, review.EnabledActions{}, []review.RuleNotApplied{refusal("request_changes: true", guestNotActing)}},
		"repository, not acting, asked off": {RequestChanges{}, ActingRepository, "", &no, review.EnabledActions{}, []review.RuleNotApplied{refusal("request_changes: false", guestNotActing)}},
		"repository, asks on":               {RequestChanges{}, ActingRepository, ActingOn, nil, review.EnabledActions{Acting: true, RequestChanges: true}, nil},
		"repository, asks on, asked on":     {RequestChanges{}, ActingRepository, ActingOn, &yes, review.EnabledActions{Acting: true, RequestChanges: true}, nil},
		"repository, asks on, asked off":    {RequestChanges{}, ActingRepository, ActingOn, &no, review.EnabledActions{Acting: true}, nil},
		"repository, asks on, mandatory, asked off": {RequestChanges{Tunable: &no}, ActingRepository, ActingOn, &no, review.EnabledActions{Acting: true, RequestChanges: true},
			[]review.RuleNotApplied{refusal("request_changes: false", mandatoryOn)}},
		"repository, asks on, the rule off, asked on": {RequestChanges{Enabled: &no}, ActingRepository, ActingOn, &yes, review.EnabledActions{Acting: true, RequestChanges: true}, nil},
		"repository, asks on, mandatory off, asked on": {RequestChanges{Enabled: &no, Tunable: &no}, ActingRepository, ActingOn, &yes, review.EnabledActions{Acting: true},
			[]review.RuleNotApplied{refusal("request_changes: true", mandatoryOff)}},
	} {
		t.Run(name, func(t *testing.T) {
			enabled, refused := Enabled(Operator{RequestChanges: tc.rule}, Enablement{Acting: tc.operator, Guest: true},
				Repository{Version: 1, Acting: tc.acting, RequestChanges: tc.asks})

			assert.Equal(t, tc.want, enabled)
			assert.Equal(t, tc.refused, refused)
		})
	}
}

func TestCheckActing_TakesOnlyTheOperatorsValues(t *testing.T) {
	for _, acting := range []Acting{"", ActingOff, ActingOn, ActingRepository} {
		assert.NoError(t, CheckActing("acting", acting))
	}
	assert.EqualError(t, CheckActing("guests.acting", "both"), `guests.acting is off, on or repository, not "both"`)
}
