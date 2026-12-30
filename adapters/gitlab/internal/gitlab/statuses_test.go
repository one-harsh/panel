package gitlab

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestMergeRequest_AStatusCountsInThePipelineGitLabWaitsForBeforeMerging(t *testing.T) {
	const madeForMerging = surfacev1.Revision("3e76000000000000000000000000000000000000")
	onBranch := Pipeline{Commit: head, Branch: "rounding"}
	for name, tc := range map[string]struct {
		pipeline string
		want     Pipeline
	}{
		"none yet":               {`null`, onBranch},
		"on the head":            {`{"id":31,"sha":"` + string(head) + `","ref":"refs/merge-requests/42/head"}`, Pipeline{ID: 31, Commit: head}},
		"on the merged result":   {`{"id":32,"sha":"` + string(madeForMerging) + `","ref":"refs/merge-requests/42/merge"}`, Pipeline{ID: 32, Commit: madeForMerging}},
		"only an earlier head's": {`{"id":30,"sha":"` + tip + `","ref":"rounding"}`, onBranch},
	} {
		mr, err := mergeRequest(t, "acme%2Ftools%2Fshop", `{"project_id":7,"source_project_id":7,"source_branch":"rounding","state":"opened","sha":"`+string(head)+`","head_pipeline":`+tc.pipeline+`}`)

		require.NoError(t, err, name)
		assert.Equal(t, tc.want, mr.Pipeline, name)
		assert.False(t, mr.FromFork, name)
	}
}

func TestStatus_IsTheLatestWithTheName(t *testing.T) {
	const statuses = projects + "7/repository/commits/" + string(head) + "/statuses?name=Panel&per_page=100"
	for name, tc := range map[string]struct {
		on     Pipeline
		target string
		listed string
		want   Status
	}{
		"in a pipeline": {Pipeline{ID: 31, Commit: head}, statuses + "&pipeline_id=31", `[{"id":4,"status":"failed","author":{"id":900}},{"id":9,"status":"success","author":{"id":6}},{"id":5,"status":"failed","author":{"id":900}}]`, Status{State: StatusSuccess, By: 6}},
		"on a branch":   {Pipeline{Commit: head, Branch: "rounding"}, statuses, `[{"id":4,"status":"failed","author":{"id":900}}]`, Status{State: StatusFailed, By: 900}},
		"there is none": {Pipeline{Commit: head, Branch: "rounding"}, statuses, `[]`, Status{}},
	} {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(asking(tc.target)).RunAndReturn(replying(200, tc.listed, nil)).Once()

		got, err := client.Status(context.Background(), "7", "Panel", tc.on)

		require.NoError(t, err, name)
		assert.Equal(t, tc.want, got, name)
	}
}

func TestSetStatus_NamesThePipelineOrElseTheBranch(t *testing.T) {
	const said = `{"state":"failed","name":"Panel","description":"Blocked","target_url":"https://link",`
	for body, on := range map[string]Pipeline{
		said + `"pipeline_id":31}`: {ID: 31, Commit: head},
		said + `"ref":"rounding"}`: {Commit: head, Branch: "rounding"},
	} {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(sending(t, http.MethodPost, projects+"7/statuses/"+string(head), body)).RunAndReturn(replying(201, `{}`, nil)).Once()

		require.NoError(t, client.SetStatus(context.Background(), "7", "Panel", on, StatusFailed, "Blocked", "https://link"), body)
	}
}
