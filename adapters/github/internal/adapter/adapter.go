package adapter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type Host interface {
	Open(ctx context.Context, owner, name string) (github.Access, error)
	PullRequest(ctx context.Context, number int) (github.PullRequest, error)
	AcknowledgeInvocation(ctx context.Context, comment int64) error
	MergeBase(ctx context.Context, target string, head surfacev1.Revision) (surfacev1.Revision, error)
	ClosingIssues(ctx context.Context, number int) ([]surfacev1.Issue, error)
	ConversationMessages(ctx context.Context, number int) ([]github.Message, error)
	PeoplesComments(ctx context.Context, pr github.PullRequest, conversation []github.Message) ([]surfacev1.Comment, error)
	Comment(ctx context.Context, number int, body string) error
	MayWrite(ctx context.Context, by github.Account) (bool, error)
	Checks(ctx context.Context, head surfacev1.Revision) ([]surfacev1.Check, error)
	Diff(ctx context.Context, number int) (map[string][]github.Lines, error)
	OwnReviews(ctx context.Context, number int) ([]github.Review, error)
	TargetRules(ctx context.Context, pr github.PullRequest) (github.TargetRules, error)
	Review(ctx context.Context, number int, head surfacev1.Revision, event github.ReviewEvent, body string, comments []github.LineComment) (int64, error)
	Dismiss(ctx context.Context, number int, review int64, message string) error
	EditReview(ctx context.Context, number int, review int64, body string) error
	OwnThreads(ctx context.Context, number int) ([]github.Thread, error)
	Reply(ctx context.Context, number int, thread github.Thread, body string) error
	Collapse(ctx context.Context, thread github.Thread) error
	Resolve(ctx context.Context, number int, thread github.Thread) error
	Unresolve(ctx context.Context, pr github.PullRequest, thread github.Thread) (bool, error)
	Resolutions(ctx context.Context, pr github.PullRequest) (map[string]github.Resolution, error)
	Role(ctx context.Context, pr github.PullRequest, by github.Account) (surfacev1.Role, error)
	OwnCheckRuns(ctx context.Context, head surfacev1.Revision) ([]github.CheckRun, error)
	CreateCheckRun(ctx context.Context, run github.CheckRun) error
}

type Adapter struct {
	host       Host
	log        io.Writer
	repository string
	number     int
	access     github.Access
	web        string
	// The App may not dismiss a review here, so it could not take back an
	// approval or a request.
	cannotWithdraw bool
}

func New(host Host, log io.Writer) *Adapter {
	return &Adapter{host: host, log: log}
}

// Highest first: the adapter picks the highest version it shares with Panel.
var speaks = []surfacev1.Version{surfacev1.Version1}

func (a *Adapter) Initialize(ctx context.Context, params surfacev1.InitializeParams) (surfacev1.InitializeResult, error) {
	shared := slices.IndexFunc(speaks, func(version surfacev1.Version) bool { return slices.Contains(params.Versions, version) })
	if shared < 0 {
		return surfacev1.InitializeResult{}, &surfacev1.NoSharedVersion{Message: "this adapter speaks version 1.0-draft"}
	}
	owner, name, found := strings.Cut(params.Repository, "/")
	if !found || owner == "" || name == "" || strings.Contains(name, "/") {
		return surfacev1.InitializeResult{}, &surfacev1.NotThisAdapters{
			Message: fmt.Sprintf("%q is not a repository on GitHub, which names one as owner/name", params.Repository)}
	}
	number, err := strconv.Atoi(params.Change)
	if err != nil || number <= 0 || strconv.Itoa(number) != params.Change {
		return surfacev1.InitializeResult{}, &surfacev1.NotThisAdapters{
			Message: fmt.Sprintf("%q is not a pull request on GitHub, which names one by its number", params.Change)}
	}
	access, err := a.host.Open(ctx, owner, name)
	if err != nil {
		return surfacev1.InitializeResult{}, err
	}
	pr, err := a.host.PullRequest(ctx, number)
	if err != nil {
		return surfacev1.InitializeResult{}, err
	}
	a.repository, a.number, a.access, a.web = params.Repository, number, access, pr.Web

	// A capability means it takes effect: each read is declared only where the
	// installation lets the adapter make it.
	yes := true
	reads := &surfacev1.CapabilitiesReads{Discussion: &yes}
	if access.Issues {
		reads.Issues = &yes
	} else {
		fmt.Fprintln(a.log, "panel-github: the App's installation cannot read issues, so the review goes without the issues the pull request closes")
	}
	if access.Checks {
		reads.Checks = &yes
	} else {
		fmt.Fprintln(a.log, "panel-github: the App's installation cannot read both checks and commit statuses, so the review goes without the head's checks")
	}
	// TODO: reply on the comments a finding agrees with, once Panel names them.
	threads := &surfacev1.CapabilitiesThreads{Lines: &yes, Replies: &yes}
	if access.Resolve {
		threads.Resolving = &yes
	} else {
		fmt.Fprintln(a.log, "panel-github: the App's installation cannot write contents, which GitHub asks for to resolve a thread, so Panel replies on the thread of a finding fixed or withdrawn and collapses its own comment")
	}
	capabilities := surfacev1.Capabilities{Reads: reads, Threads: threads, Conversation: &yes}
	if access.React {
		capabilities.Acknowledge = &yes
	} else {
		fmt.Fprintln(a.log, "panel-github: the App's installation cannot write issues, which GitHub asks for to react to a comment, so a comment that asks for a review gets no reaction")
	}
	if access.Record {
		capabilities.Record, capabilities.PreviousReview = &yes, &yes
	} else {
		fmt.Fprintln(a.log, "panel-github: the App's installation cannot write checks, so Panel's record of the review is not kept, the next review covers the whole change, and no check says whether the change is blocked")
	}
	approves, requests, err := a.reviewsCount(ctx, pr)
	if err != nil {
		return surfacev1.InitializeResult{}, err
	}
	capabilities.Actions = &surfacev1.CapabilitiesActions{Approve: &approves, RequestChanges: &requests, Check: &access.Record}
	return surfacev1.InitializeResult{Version: speaks[shared], Capabilities: capabilities}, nil
}

func (a *Adapter) ReadChange(ctx context.Context) (surfacev1.ReadChangeResult, error) {
	pr, err := a.host.PullRequest(ctx, a.number)
	if err != nil {
		return surfacev1.ReadChangeResult{}, asRead(err)
	}
	mergeBase, err := a.host.MergeBase(ctx, pr.Target, pr.Head)
	if err != nil {
		return surfacev1.ReadChangeResult{}, asRead(err)
	}
	result := surfacev1.ReadChangeResult{
		Change:      surfacev1.Change{Repository: a.repository, Head: pr.Head, Target: pr.Target, MergeBase: mergeBase},
		Description: pr.Description,
	}
	conversation, err := a.host.ConversationMessages(ctx, a.number)
	if err != nil {
		return surfacev1.ReadChangeResult{}, asRead(err)
	}
	result.Answers = a.answersIn(conversation)
	if result.Discussion, err = a.host.PeoplesComments(ctx, pr, conversation); err != nil {
		return surfacev1.ReadChangeResult{}, asRead(err)
	}
	if a.access.Issues {
		if result.Issues, err = a.host.ClosingIssues(ctx, a.number); err != nil {
			return surfacev1.ReadChangeResult{}, asRead(err)
		}
	}
	// Checks are the head's as read here, so they never describe other code
	// than the change returned.
	if a.access.Checks {
		if result.Checks, err = a.host.Checks(ctx, pr.Head); err != nil {
			return surfacev1.ReadChangeResult{}, asRead(err)
		}
	}
	return result, nil
}

func (a *Adapter) StillStands(ctx context.Context, params surfacev1.StillStandsParams) (surfacev1.StillStandsResult, error) {
	if params.Change.Repository != a.repository {
		return surfacev1.StillStandsResult{Stands: false}, nil
	}
	pr, err := a.host.PullRequest(ctx, a.number)
	var gone *surfacev1.NotThisAdapters
	if errors.As(err, &gone) {
		return surfacev1.StillStandsResult{Stands: false}, nil
	}
	if err != nil {
		return surfacev1.StillStandsResult{}, err
	}
	// GitHub closes a pull request whose branch is deleted, so a closed one
	// covers both ways a change stops being held.
	if !pr.Open {
		return surfacev1.StillStandsResult{Stands: false}, nil
	}
	mergeBase, err := a.host.MergeBase(ctx, pr.Target, pr.Head)
	if err != nil {
		return surfacev1.StillStandsResult{}, asRead(err)
	}
	now := surfacev1.Change{Repository: a.repository, Head: pr.Head, Target: pr.Target, MergeBase: mergeBase}
	return surfacev1.StillStandsResult{Stands: now == params.Change, Now: &now}, nil
}

// A pull request found at initialize that a later read cannot find is a read
// that failed, never a change that is not this adapter's.
func asRead(err error) error {
	var unknown *surfacev1.NotThisAdapters
	if errors.As(err, &unknown) {
		return &surfacev1.CouldNotRead{Message: unknown.Message}
	}
	return err
}
