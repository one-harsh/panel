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
	Role(ctx context.Context, project string) (int, error)
	ClosingIssues(ctx context.Context, project string, iid int) ([]gitlab.Issue, error)
	IssuesRestricted(ctx context.Context, project string) (bool, error)
}

type Options struct {
	// Also read issues that some readers of the merge request cannot see.
	IncludeConfidential bool
}

type Adapter struct {
	host       Host
	log        io.Writer
	options    Options
	repository string
	project    string
	iid        int
	readIssues bool
}

func New(host Host, log io.Writer, options Options) *Adapter {
	return &Adapter{host: host, log: log, options: options}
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
	readIssues, err := a.mayReadIssues(ctx, mr.Project)
	if err != nil {
		return surfacev1.InitializeResult{}, err
	}
	a.repository, a.project, a.iid, a.readIssues = params.Repository, mr.Project, iid, readIssues
	// TODO: declare the discussion and checks once they are read, each only where
	// the token's user may read it.
	capabilities := surfacev1.Capabilities{}
	if readIssues {
		capabilities.Reads = &surfacev1.CapabilitiesReads{Issues: &readIssues}
	}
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
	if a.readIssues {
		if result.Issues, err = a.issues(ctx); err != nil {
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

// TODO: publish to GitLab. Until then a retry cannot help.
func (a *Adapter) Publish(context.Context, surfacev1.PublishParams) (surfacev1.PublishResult, error) {
	return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{Message: "this adapter does not publish to GitLab yet"}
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
