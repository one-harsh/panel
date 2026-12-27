package logging

import (
	"time"

	contextlogging "github.com/one-harsh/context-logging"

	"github.com/one-harsh/panel/internal/review"
)

const (
	KeyRepository       = "repository"
	KeyHeadRevision     = "head_revision"
	KeyMergeBase        = "merge_base"
	KeyTarget           = "target"
	KeyBaseRevision     = "base_revision"
	KeyPersona          = "persona"
	KeyLens             = "lens"
	KeyPartition        = "partition"
	KeyFinding          = "finding"
	KeyRecursOf         = "recurs_of"
	KeyResolvedBy       = "resolved_by"
	KeySeverity         = "severity"
	KeyOutcome          = "outcome"
	KeyGitCommand       = "git_command"
	KeyDuration         = "duration"
	KeyModel            = "model"
	KeyInputTokens      = "input_tokens"
	KeyCachedTokens     = "cached_tokens"
	KeyCacheWriteTokens = "cache_write_tokens"
	KeyOutputTokens     = "output_tokens"
	KeyTool             = "tool"
	KeyTurn             = "turn"
	KeyProblems         = "problems"
	KeyClaims           = "claims"
	KeyClaim            = "claim"
	KeyUnread           = "unread"
	KeyReason           = "reason"
	KeyRule             = "rule"
	KeyGrantedTokens    = "granted_tokens"
	KeyOvershootTokens  = "overshoot_tokens"
	KeySurface          = "surface"
	KeyMethod           = "method"
	KeyRequest          = "request"
	KeyAttempt          = "attempt"
	KeyLine             = "line"
	KeyBytes            = "bytes"
	KeyVariable         = "variable"
	KeyOutputLimit      = "output_limit"
	KeyPreviousHead     = "previous_head"
	KeyCarried          = "carried"
	KeyScope            = "scope"
	KeyResult           = "result"
	KeyClosure          = "closure"
	KeyConcurs          = "concurs"
	KeyRechecks         = "rechecks"
	KeyUnchanged        = "unchanged_hunks"
	KeyGuest            = "guest"
	KeyActing           = "acting"
	KeyRequestChanges   = "request_changes"
)

// A review binds to head, merge base and target together, so the three are
// never bound apart.
func Review(change review.Change) []Field {
	return []Field{
		contextlogging.StringField(KeyRepository, change.Repository),
		contextlogging.StringField(KeyHeadRevision, string(change.Standing.Head)),
		contextlogging.StringField(KeyMergeBase, string(change.Standing.MergeBase)),
		contextlogging.StringField(KeyTarget, change.Standing.Target),
	}
}

func BaseRevision(revision review.Revision) Field {
	return contextlogging.StringField(KeyBaseRevision, string(revision))
}

func Persona(name string) Field {
	return contextlogging.StringField(KeyPersona, name)
}

func Lens(lens review.Lens) Field {
	return contextlogging.StringField(KeyLens, string(lens))
}

func Partition(id review.PartitionID) Field {
	return contextlogging.StringField(KeyPartition, string(id))
}

func ResolvedBy(resolver string) Field {
	return contextlogging.StringField(KeyResolvedBy, resolver)
}

func Finding(id review.FindingID) Field {
	return contextlogging.StringField(KeyFinding, string(id))
}

func RecursOf(id review.FindingID) Field {
	return contextlogging.StringField(KeyRecursOf, string(id))
}

func Severity(severity review.Severity) Field {
	return contextlogging.StringField(KeySeverity, string(severity))
}

func Outcome(outcome review.Outcome) Field {
	return contextlogging.StringField(KeyOutcome, string(outcome))
}

func GitCommand(name string) Field {
	return contextlogging.StringField(KeyGitCommand, name)
}

func Duration(elapsed time.Duration) Field {
	return contextlogging.DurationField(KeyDuration, elapsed)
}

func Model(name string) Field {
	return contextlogging.StringField(KeyModel, name)
}

func Tokens(input, cached, cacheWrite, output int) []Field {
	return []Field{
		contextlogging.IntField(KeyInputTokens, input),
		contextlogging.IntField(KeyCachedTokens, cached),
		contextlogging.IntField(KeyCacheWriteTokens, cacheWrite),
		contextlogging.IntField(KeyOutputTokens, output),
	}
}

func Granted(tokens int) Field {
	return contextlogging.IntField(KeyGrantedTokens, tokens)
}

func Overshoot(tokens int) Field {
	return contextlogging.IntField(KeyOvershootTokens, tokens)
}

func OutputLimit(tokens int) Field {
	return contextlogging.IntField(KeyOutputLimit, tokens)
}

func Tool(name string) Field {
	return contextlogging.StringField(KeyTool, name)
}

func Turn(number int) Field {
	return contextlogging.IntField(KeyTurn, number)
}

func Problems(count int) Field {
	return contextlogging.IntField(KeyProblems, count)
}

func Claims(count int) Field {
	return contextlogging.IntField(KeyClaims, count)
}

func Surface(name string) Field {
	return contextlogging.StringField(KeySurface, name)
}

// A protocol call is known by its method and the id it carries on the wire.
func Call(method, request string) []Field {
	return []Field{
		contextlogging.StringField(KeyMethod, method),
		contextlogging.StringField(KeyRequest, request),
	}
}

func Attempt(number int) Field {
	return contextlogging.IntField(KeyAttempt, number)
}

func Line(text string) Field {
	return contextlogging.StringField(KeyLine, text)
}

func Bytes(count int) Field {
	return contextlogging.IntField(KeyBytes, count)
}

func Variable(name string) Field {
	return contextlogging.StringField(KeyVariable, name)
}

func Error(err error) Field {
	return contextlogging.ErrorField(err)
}

func Claim(id string) Field {
	return contextlogging.StringField(KeyClaim, id)
}

func Unread(lines string) Field {
	return contextlogging.StringField(KeyUnread, lines)
}

func PreviousHead(revision review.Revision) Field {
	return contextlogging.StringField(KeyPreviousHead, string(revision))
}

func Carried(count int) Field {
	return contextlogging.IntField(KeyCarried, count)
}

func Reason(text string) Field {
	return contextlogging.StringField(KeyReason, text)
}

func Rule(name string) Field {
	return contextlogging.StringField(KeyRule, name)
}

func Scope(scope review.Scope) Field {
	return contextlogging.StringField(KeyScope, string(scope))
}

func Result(result review.RecheckResult) Field {
	return contextlogging.StringField(KeyResult, string(result))
}

func Closure(cause review.ClosureCause) Field {
	return contextlogging.StringField(KeyClosure, string(cause))
}

func Concurs(concurs bool) Field {
	return contextlogging.BoolField(KeyConcurs, concurs)
}

func Rechecks(lenses int) Field {
	return contextlogging.IntField(KeyRechecks, lenses)
}

func Unchanged(hunks int) Field {
	return contextlogging.IntField(KeyUnchanged, hunks)
}

func EnabledActions(guest bool, enabled review.EnabledActions) []Field {
	return []Field{
		contextlogging.BoolField(KeyGuest, guest),
		contextlogging.BoolField(KeyActing, enabled.Acting),
		contextlogging.BoolField(KeyRequestChanges, enabled.RequestChanges),
	}
}
