package rules

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/one-harsh/panel/internal/review"
)

type Acting string

const (
	ActingOff        Acting = "off"
	ActingOn         Acting = "on"
	ActingRepository Acting = "repository"
)

type Enablement struct {
	Acting Acting
	Guest  bool
}

// Left out, requesting changes is on and a repository may turn it off.
type RequestChanges struct {
	Enabled *bool `yaml:"enabled"`
	Tunable *bool `yaml:"tunable"`
}

func (r RequestChanges) enabled() bool { return r.Enabled == nil || *r.Enabled }

func (r RequestChanges) tunable() bool { return r.Tunable == nil || *r.Tunable }

// A repository's ask that does not count is kept with Panel's reason, so
// nothing is silently lost.
func Enabled(operator Operator, enablement Enablement, repository Repository) (review.EnabledActions, []review.RuleNotApplied) {
	var notApplied []review.RuleNotApplied
	refuse := func(rule, reason string) {
		notApplied = append(notApplied, review.RuleNotApplied{File: File, Rule: rule, Reason: reason})
	}
	undecided := "the operator has not let this repository decide"
	if enablement.Guest {
		undecided = "the operator has not let guests decide"
	}
	decides := enablement.Acting == ActingRepository

	var enabled review.EnabledActions
	switch enablement.Acting {
	case ActingOn:
		enabled.Acting = true
	case ActingRepository:
		enabled.Acting = repository.Acting == ActingOn
	}
	// An ask that does not count is listed even where the outcome agrees, so a
	// repository's maintainers can tell an ignored rule from an honoured one.
	if repository.Acting != "" && !decides {
		refuse("acting: "+string(repository.Acting), undecided+" whether Panel acts on a review's verdict")
	}

	enabled.RequestChanges = operator.RequestChanges.enabled()
	asked := repository.RequestChanges
	var rule string
	if asked != nil {
		rule = "request_changes: " + strconv.FormatBool(*asked)
	}
	switch {
	// A guest is acted on not at all by default, not even by requesting
	// changes.
	case enablement.Guest && !decides:
		enabled.RequestChanges = enabled.RequestChanges && enabled.Acting
		if asked != nil {
			refuse(rule, undecided+" whether Panel requests changes")
		}
	case enablement.Guest && !enabled.Acting:
		// TODO: may a guest the operator lets decide request changes without
		// turning acting on? The guest paragraph says a guest is acted on not
		// at all by default and leaves other guest defaults to the operator;
		// until that is settled, requesting changes follows acting.
		enabled.RequestChanges = false
		if asked != nil {
			refuse(rule, "this guest's rules do not turn acting on, and for a guest requesting changes follows acting")
		}
	case asked != nil:
		if !operator.RequestChanges.tunable() {
			refuse(rule, fmt.Sprintf("the operator's rules make requesting changes %s, which a repository cannot change", onOrOff(enabled.RequestChanges)))
			break
		}
		enabled.RequestChanges = *asked
	}
	return enabled, notApplied
}

func onOrOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func checkActing(field string, acting Acting, allowed ...Acting) error {
	if acting == "" || slices.Contains(allowed, acting) {
		return nil
	}
	names := make([]string, len(allowed))
	for i, value := range allowed {
		names[i] = string(value)
	}
	return fmt.Errorf("%s is %s or %s, not %q", field, strings.Join(names[:len(names)-1], ", "), names[len(names)-1], shortened(string(acting)))
}

func CheckActing(field string, acting Acting) error {
	return checkActing(field, acting, ActingOff, ActingOn, ActingRepository)
}
