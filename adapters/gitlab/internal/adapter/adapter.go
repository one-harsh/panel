package adapter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type Host interface {
	MergeRequest(ctx context.Context, project string, iid int) (gitlab.MergeRequest, error)
	MergeBase(ctx context.Context, project, target string, head surfacev1.Revision) (surfacev1.Revision, error)
	Scopes(ctx context.Context) ([]string, error)
	User(ctx context.Context) (int64, error)
	Role(ctx context.Context, project string, user int64) (int, error)
	IsPerson(ctx context.Context, user int64) (bool, error)
	ClosingIssues(ctx context.Context, project string, iid int) ([]gitlab.Issue, error)
	IssuesRestricted(ctx context.Context, project string) (bool, error)
	DiscussionsBy(ctx context.Context, project string, iid int, author int64) ([]gitlab.Discussion, error)
	Diff(ctx context.Context, project string, iid int) (gitlab.Diff, error)
	Drafts(ctx context.Context, project string, iid int) ([]gitlab.Draft, error)
	DeleteDraft(ctx context.Context, project string, iid int, id int64) error
	AddDraft(ctx context.Context, project string, iid int, body string, on gitlab.Spot) error
	AddReply(ctx context.Context, project string, iid int, discussion, body string, resolve bool) error
	PublishDrafts(ctx context.Context, project string, iid int, summary string) error
	Comment(ctx context.Context, project string, iid int, body string) error
	Comments(ctx context.Context, project string, iid int, head surfacev1.Revision) ([]gitlab.Comment, error)
	EditedByOthers(ctx context.Context, project string, iid int) (map[int64]bool, error)
	UneditedByOthers(ctx context.Context, note, user int64) (body string, unedited bool, err error)
	EditComment(ctx context.Context, project string, iid int, note int64, body string) error
	Reply(ctx context.Context, project string, iid int, discussion, body string) error
	Resolve(ctx context.Context, project string, iid int, discussion string) error
	Unresolve(ctx context.Context, project string, iid int, discussion string) error
	Status(ctx context.Context, project, name string, on gitlab.Pipeline) (gitlab.Status, error)
	SetStatus(ctx context.Context, project, name string, on gitlab.Pipeline, state, description, link string) error
	Approvals(ctx context.Context, project string, iid int) (gitlab.Approvals, error)
	Approve(ctx context.Context, project string, iid int, head surfacev1.Revision) error
	WithdrawApproval(ctx context.Context, project string, iid int) error
	ChangeRequestsBlock(ctx context.Context, path string, iid int) (bool, error)
	HasRequestedChanges(ctx context.Context, path string, iid int, user int64) (bool, error)
	RequestChanges(ctx context.Context, path string, iid int) error
	WithdrawChangeRequest(ctx context.Context, path string, iid int) error
	ReactWithEyes(ctx context.Context, project string, iid int, user int64) error
	ReactToCommentWithEyes(ctx context.Context, project string, iid int, note, user int64) error
}

type Options struct {
	// Also read issues and comments that some readers of the merge request cannot see.
	IncludeConfidential bool
}

type Adapter struct {
	host       Host
	log        io.Writer
	options    Options
	repository string
	project    string
	web        string
	iid        int
	user       int64
	author     int64
	reads      surfacev1.CapabilitiesReads
	checks     bool
	// Whether Panel's account had approved when the session started.
	approved bool
	accounts map[int64]account
}

func New(host Host, log io.Writer, options Options) *Adapter {
	return &Adapter{host: host, log: log, options: options, accounts: map[int64]account{}}
}

// Highest first, because the first version Panel also speaks is used.
var speaks = []surfacev1.Version{surfacev1.Version1}

// A project's path is one or more groups, then the project's name. No part may
// start or end with a dot, so a proxy that decodes the path never sees . or ..
// https://docs.gitlab.com/user/reserved_names/#rules-for-usernames-project-and-group-names-and-slugs
var projectPath = regexp.MustCompile(`^` + slug + `(/` + slug + `)+$`)

const slug = `[A-Za-z0-9_]([A-Za-z0-9_.-]*[A-Za-z0-9_-])?`

func (a *Adapter) Initialize(ctx context.Context, params surfacev1.InitializeParams) (surfacev1.InitializeResult, error) {
	shared := slices.IndexFunc(speaks, func(version surfacev1.Version) bool { return slices.Contains(params.Versions, version) })
	if shared < 0 {
		return surfacev1.InitializeResult{}, &surfacev1.NoSharedVersion{Message: "this adapter speaks version 1.0-draft"}
	}
	if !projectPath.MatchString(params.Repository) {
		return surfacev1.InitializeResult{}, &surfacev1.NotThisAdapters{
			Message: fmt.Sprintf("%q is not a project on GitLab, which names one by its path, as group/project or group/subgroup/project", params.Repository)}
	}
	iid, err := strconv.Atoi(params.Change)
	if err != nil || iid <= 0 || strconv.Itoa(iid) != params.Change {
		return surfacev1.InitializeResult{}, &surfacev1.NotThisAdapters{
			Message: fmt.Sprintf("%q is not a merge request on GitLab, which names one by its number", params.Change)}
	}
	mr, err := a.host.MergeRequest(ctx, params.Repository, iid)
	if err != nil {
		return surfacev1.InitializeResult{}, err
	}
	if err := a.checkToken(ctx); err != nil {
		return surfacev1.InitializeResult{}, err
	}
	user, err := a.host.User(ctx)
	if err != nil {
		return surfacev1.InitializeResult{}, asRead(err)
	}
	reads, role, err := a.mayRead(ctx, mr.Project, user)
	if err != nil {
		return surfacev1.InitializeResult{}, err
	}
	a.repository, a.project, a.web, a.iid = params.Repository, mr.Project, mr.Web, iid
	a.user, a.author, a.reads, a.checks = user, mr.Author, reads, a.maySetCheck(mr, role)
	// TODO: declare checks once they are read, where the token's user may read them.
	// TODO: declare threads about the whole change once a finding about it gets one.
	yes := true
	capabilities := surfacev1.Capabilities{Threads: &surfacev1.CapabilitiesThreads{Lines: &yes, Files: &yes, Replies: &yes, Resolving: &yes}, Record: &yes, Acknowledge: &yes}
	if reads != (surfacev1.CapabilitiesReads{}) {
		capabilities.Reads = &reads
	}
	approves, requests, err := a.reviewsCount(ctx, mr, role)
	if err != nil {
		return surfacev1.InitializeResult{}, err
	}
	capabilities.Actions = &surfacev1.CapabilitiesActions{Approve: &approves, RequestChanges: &requests, Check: &a.checks}
	// A reply on a thread counts by its author's role too, as a comment does.
	capabilities.PreviousReview = reads.Discussion
	// Panel answers only people who can write, so it has to read their roles.
	capabilities.Conversation = reads.Discussion
	return surfacev1.InitializeResult{Version: speaks[shared], Capabilities: capabilities}, nil
}

func (a *Adapter) ReadChange(ctx context.Context) (surfacev1.ReadChangeResult, error) {
	mr, err := a.host.MergeRequest(ctx, a.project, a.iid)
	if err != nil {
		return surfacev1.ReadChangeResult{}, asRead(err)
	}
	change, err := a.change(ctx, mr)
	if err != nil {
		return surfacev1.ReadChangeResult{}, err
	}
	result := surfacev1.ReadChangeResult{Change: change, Description: mr.Description}
	if a.reads.Issues != nil {
		if result.Issues, err = a.issues(ctx); err != nil {
			return surfacev1.ReadChangeResult{}, err
		}
	}
	if a.reads.Discussion != nil {
		said, err := a.host.Comments(ctx, a.project, a.iid, mr.Head)
		if err != nil {
			return surfacev1.ReadChangeResult{}, asRead(err)
		}
		if result.Discussion, err = a.discussion(ctx, said); err != nil {
			return surfacev1.ReadChangeResult{}, err
		}
		if result.Answers, err = a.answersIn(ctx, said); err != nil {
			return surfacev1.ReadChangeResult{}, err
		}
	}
	return result, nil
}

func (a *Adapter) StillStands(ctx context.Context, params surfacev1.StillStandsParams) (surfacev1.StillStandsResult, error) {
	mr, err := a.host.MergeRequest(ctx, a.project, a.iid)
	if err != nil {
		return surfacev1.StillStandsResult{}, asRead(err)
	}
	if !mr.Open {
		return surfacev1.StillStandsResult{Stands: false}, nil
	}
	now, err := a.change(ctx, mr)
	if err != nil {
		return surfacev1.StillStandsResult{}, err
	}
	return surfacev1.StillStandsResult{Stands: now == params.Change, Now: &now}, nil
}

func (a *Adapter) change(ctx context.Context, mr gitlab.MergeRequest) (surfacev1.Change, error) {
	mergeBase, err := a.host.MergeBase(ctx, a.project, mr.Target, mr.Head)
	if err != nil {
		return surfacev1.Change{}, asRead(err)
	}
	return surfacev1.Change{Repository: a.repository, Head: mr.Head, Target: mr.Target, MergeBase: mergeBase}, nil
}

// GitLab answers 404 both when a merge request is gone and when the token's user
// can no longer see it. After initialize has found it, a 404 is treated as a
// failed read, not as a merge request that no longer exists.
func asRead(err error) error {
	var unknown *surfacev1.NotThisAdapters
	if errors.As(err, &unknown) {
		return &surfacev1.CouldNotRead{Message: unknown.Message}
	}
	return err
}
