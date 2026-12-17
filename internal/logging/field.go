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
	KeyGrantedTokens    = "granted_tokens"
	KeyOvershootTokens  = "overshoot_tokens"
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

func Finding(id review.FindingID) Field {
	return contextlogging.StringField(KeyFinding, string(id))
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

func Error(err error) Field {
	return contextlogging.ErrorField(err)
}
