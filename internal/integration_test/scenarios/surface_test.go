package scenarios

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/frontend/cli"
	"github.com/one-harsh/panel/internal/herald"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/internal/surface/adapter"
	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/client"
)

const hostCredential = "ghs_scenario-credential"

// A code host's adapter behind the surface seam's mockery mock: each method
// answered as the scenario scripts it, raw, as an adapter would write it.
type host struct {
	conn   *adapter.MockConn
	mu     sync.Mutex
	calls  []string
	params map[string][]map[string]any
}

type answer func(attempt int) (string, error)

func result(raw string) answer { return func(int) (string, error) { return raw, nil } }

func hostAnswering(t *testing.T, answers map[string]answer) *host {
	t.Helper()
	h := &host{conn: adapter.NewMockConn(t), params: map[string][]map[string]any{}}
	h.conn.EXPECT().RoundTrip(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
		var params map[string]any
		require.NoError(t, json.Unmarshal(call.Params, &params))
		h.mu.Lock()
		h.calls = append(h.calls, call.Method)
		h.params[call.Method] = append(h.params[call.Method], params)
		attempt := len(h.params[call.Method])
		h.mu.Unlock()
		respond, ok := answers[call.Method]
		if !ok {
			t.Errorf("the adapter was asked %s, which the scenario does not expect", call.Method)
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: call.Method}
		}
		raw, err := respond(attempt)
		if err != nil {
			return nil, err
		}
		return json.RawMessage(raw), nil
	}).Maybe()
	h.conn.EXPECT().Close(mock.Anything).Return(nil).Once()
	return h
}

func (h *host) asked() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.calls...)
}

func (h *host) sent(method string) []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.params[method]
}

// The command wired to the scenario's model and adapter; the built-in
// terminal is a mock no call is expected of, so starting it fails.
func wiredToHost(t *testing.T, provider inference.Provider, h *host) cli.Wire {
	return func(_ settings.Settings, _ io.Writer, logger *logging.Logger) (cli.Wiring, error) {
		return cli.Wiring{
			Runner:   directRunner(provider, logger),
			Terminal: cli.NewMockLauncher(t),
			Adapter: func(_ context.Context, configured settings.Surface, logger *logging.Logger) (*client.Client, error) {
				assert.Equal(t, []string{"/opt/panel/bin/panel-github", "--config", "/etc/panel/github.yaml"}, configured.Command)
				return adapter.Connect(h.conn, configured, logger)
			},
			PublishRetry: herald.Retry{Attempts: 3, Backoff: time.Millisecond},
		}, nil
	}
}

func onTheHost(t *testing.T) (*integration_test.Repository, string, string) {
	t.Helper()
	return onTheHostWith(t, nil, "")
}

// The same, with files on the target the change branched from and more of
// the operator's settings.
func onTheHostWith(t *testing.T, onMain map[string]string, more string) (*integration_test.Repository, string, string) {
	t.Helper()
	fixture := featureBranchOff(t, onMain)
	settingsPath := hostSettings(t, more)
	t.Chdir(fixture.Dir)
	return fixture, settingsPath, changeOn(fixture)
}

func hostSettings(t *testing.T, more string) string {
	t.Helper()
	settingsPath, _ := operatorSettingsWith(t, "trailer: powered by Panel\nsurfaces:\n  github:\n"+
		"    command: [/opt/panel/bin/panel-github, --config, /etc/panel/github.yaml]\n"+
		"    environment: [PANEL_SCENARIO_GITHUB_KEY]\n    timeout: 30s\n"+more)
	t.Setenv("PANEL_SCENARIO_GITHUB_KEY", hostCredential)
	return settingsPath
}

func changeOn(fixture *integration_test.Repository) string {
	return `{"repository":"acme/shop","head":"` + fixture.Git("rev-parse", "feature") + `","target":"main","merge_base":"` + fixture.Git("rev-parse", "main") + `"}`
}

func reviewOnHost(t *testing.T, settingsPath string, provider inference.Provider, h *host, more ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	args := append([]string{"review", "--settings", settingsPath, "--surface", "github", "--repository", "acme/shop", "--change", "42"}, more...)
	code := cli.RunWith("v1", args, &stdout, &stderr, wiredToHost(t, provider, h))
	return code, stdout.String(), stderr.String()
}

func readChange(change string) answer {
	return result(`{"change":` + change + `,"description":"Name the amount\n\nSo the total reads plainly.","issues":[{"reference":"#12","title":"Totals","body":"Totals must read plainly."}]}`)
}

func stands(change string) answer { return result(`{"stands":true,"now":` + change + `}`) }

const declaringEverything = `{"version":"1.0-draft","capabilities":{"reads":{"issues":true},"threads":{"lines":true,"files":true,"replies":true,"resolving":true},` +
	`"actions":{"approve":true,"request_changes":true,"check":true}}}`

func TestSurface_AChangeTheAdapterReadsIsReviewedAndPublishedThereInPanelsTerms(t *testing.T) {
	for name, declared := range map[string]string{
		"an adapter declaring every action":  declaringEverything,
		"an adapter declaring no capability": `{"version":"1.0-draft","capabilities":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			fixture, settingsPath, change := onTheHost(t)
			var h *host
			h = hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize:  result(declared),
				surfacev1.MethodReadChange:  readChange(change),
				surfacev1.MethodStillStands: stands(change),
				surfacev1.MethodPublish: func(int) (string, error) {
					lead := h.sent("publish")[0]["review"].(map[string]any)["findings"].([]any)[0].(map[string]any)["id"].(string)
					return `{"threads":[{"finding":"` + lead + `","thread":"PRRT_1"}]}`, nil
				},
			})
			artifactPath := filepath.Join(t.TempDir(), "review.json")

			code, stdout, stderr := reviewOnHost(t, settingsPath, answering(t), h, "--artifact", artifactPath)

			require.Equal(t, 0, code, stderr)
			assert.True(t, strings.HasPrefix(stdout, "\nTranscript: "), "nothing of the review goes to the terminal when it goes to a surface: %q", stdout)
			assert.Equal(t, []string{"initialize", "read_change", "still_stands", "publish"}, h.asked())
			assert.Equal(t, map[string]any{"versions": []any{"1.0-draft"}, "repository": "acme/shop", "change": "42"}, h.sent("initialize")[0])

			var artifact review.Artifact
			require.NoError(t, json.Unmarshal([]byte(read(t, filepath.Dir(artifactPath), "review.json")), &artifact))
			assert.Equal(t, "acme/shop", artifact.Change.Repository)
			assert.Equal(t, fixture.Git("rev-parse", "feature"), string(artifact.Change.Standing.Head))
			assert.Equal(t, "Name the amount\n\nSo the total reads plainly.", artifact.Change.Description, "the description is the host's")
			if declared == declaringEverything {
				assert.Equal(t, []review.Issue{{Reference: "#12", Title: "Totals", Body: "Totals must read plainly."}}, artifact.Change.Issues)
			} else {
				assert.Empty(t, artifact.Change.Issues, "issues not offered are never read")
			}
			assert.Equal(t, review.OutcomeBlocked, artifact.Verdict.Outcome)

			publish := h.sent("publish")[0]
			if declared == declaringEverything {
				assert.Equal(t, map[string]any{"request_changes": "withdraw", "approve": false, "check": "none"}, publish["actions"],
					"a repository the operator has not configured is a guest, where nothing is acted on and no request of Panel's is left standing")
			} else {
				assert.Equal(t, map[string]any{"request_changes": "leave", "approve": false, "check": "none"}, publish["actions"],
					"an action the adapter did not declare is never sent")
			}
			assert.Equal(t, &review.EnabledActions{}, artifact.EnabledActions)
			assert.Equal(t, h.sent("still_stands")[0]["change"], publish["change"])
			assert.Len(t, publish["key"], 64)
			published := publish["review"].(map[string]any)
			assert.Equal(t, map[string]any{"outcome": "blocked", "holds": []any{"blocked", "needs_a_person"}}, published["verdict"])
			assert.Equal(t, "One unrounded amount.", published["summary"], "the summary as the Synthesizer wrote it, never rendered")
			assert.Equal(t, "powered by Panel", published["trailer"])
			assert.Equal(t, artifact.StartedAt.Format(time.RFC3339Nano), published["started_at"], "the review's times cross as the artifact holds them")
			assert.Equal(t, artifact.FinishedAt.Format(time.RFC3339Nano), published["finished_at"])
			findings := published["findings"].([]any)
			require.Len(t, findings, len(artifact.Findings), "every finding crosses")
			first := findings[0].(map[string]any)
			assert.Equal(t, string(artifact.Findings[0].ID), first["id"])
			assert.NotEmpty(t, first["citations"])
			assert.Len(t, first["merged_from"], 2)
			assert.Len(t, published["excluded"], len(artifact.Plan.Excluded))
			assert.Len(t, published["risks"], len(artifact.Risks))
		})
	}
}

func TestSurface_TheRulesAreReadFromTheTargetBranchNotATagOfItsName(t *testing.T) {
	fixture, settingsPath, change := onTheHost(t)
	branch := fixture.Git("rev-parse", "refs/heads/main")
	fixture.Git("tag", "main", "feature")
	h := hostAnswering(t, map[string]answer{
		surfacev1.MethodInitialize:  result(declaringEverything),
		surfacev1.MethodReadChange:  readChange(change),
		surfacev1.MethodStillStands: stands(change),
		surfacev1.MethodPublish:     result(`{"threads":[]}`),
	})
	artifactPath := filepath.Join(t.TempDir(), "review.json")

	code, _, stderr := reviewOnHost(t, settingsPath, answering(t), h, "--artifact", artifactPath)

	require.Equal(t, 0, code, stderr)
	var artifact review.Artifact
	require.NoError(t, json.Unmarshal([]byte(read(t, filepath.Dir(artifactPath), "review.json")), &artifact))
	assert.Equal(t, branch, string(artifact.BaseRevision), "a tag pushed under the target's name never supplies the rules")
}

func TestSurface_ATargetTheCheckoutHoldsOnlyAsATagIsRefusedAndNothingIsReviewed(t *testing.T) {
	fixture, settingsPath, change := onTheHost(t)
	fixture.Git("tag", "main", "refs/heads/main")
	fixture.Git("branch", "-D", "main")
	h := hostAnswering(t, map[string]answer{
		surfacev1.MethodInitialize: result(declaringEverything),
		surfacev1.MethodReadChange: readChange(change),
	})
	m := integration_test.NewModel(t, integration_test.Script{})

	code, _, stderr := reviewOnHost(t, settingsPath, m.Provider, h)

	assert.NotEqual(t, 0, code)
	assert.Contains(t, stderr, `there is no branch "main" in this checkout`)
	assert.Equal(t, []string{"initialize", "read_change"}, h.asked())
	assert.Empty(t, m.Requests(integration_test.ScoutTask))
}

func TestSurface_AnIncoherentDeclarationIsRefusedAtInitializeAndNothingIsReviewed(t *testing.T) {
	_, settingsPath, _ := onTheHost(t)
	h := hostAnswering(t, map[string]answer{
		surfacev1.MethodInitialize: result(`{"version":"1.0-draft","capabilities":{"threads":{"replies":true,"resolving":true}}}`),
	})

	code, _, stderr := reviewOnHost(t, settingsPath, inference.NewMockProvider(t), h)

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "surface adapter: initialize: initialize's result breaks the protocol")
	assert.Contains(t, stderr, "/capabilities/threads", "the refusal names what is incoherent")
	assert.Equal(t, []string{"initialize"}, h.asked(), "an adapter refused is asked nothing more, and closed")
}

func TestSurface_NothingIsPublishedForAChangeThatNoLongerStands(t *testing.T) {
	notStanding := func(change string) answer { return result(`{"stands":false,"now":` + change + `}`) }
	retargeted := func(change string) answer {
		return result(`{"stands":true,"now":` + strings.Replace(change, `"target":"main"`, `"target":"release"`, 1) + `}`)
	}
	unreadable := func(string) answer {
		return func(int) (string, error) {
			return "", &jsonrpc.Error{Code: surfacev1.CodeNotPermitted, Message: "token " + hostCredential + " cannot read pulls"}
		}
	}
	const outdated = "panel: the review is outdated and was not published: the change moved on its surface while it was reviewed\n"
	for name, tc := range map[string]struct {
		standing func(change string) answer
		code     int
		want     string
	}{
		"the host says it does not stand": {notStanding, 0, outdated},
		"the change was retargeted":       {retargeted, 0, outdated},
		"the host could not say": {unreadable, 1,
			"whether the change still stands could not be read: surface adapter: still_stands: not permitted: token [masked] cannot read pulls"},
	} {
		t.Run(name, func(t *testing.T) {
			_, settingsPath, change := onTheHost(t)
			h := hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize:  result(declaringEverything),
				surfacev1.MethodReadChange:  readChange(change),
				surfacev1.MethodStillStands: tc.standing(change),
			})
			artifactPath := filepath.Join(t.TempDir(), "review.json")

			code, _, stderr := reviewOnHost(t, settingsPath, answering(t), h, "--artifact", artifactPath)

			assert.Equal(t, tc.code, code, "an outdated review is no failure; a failed read is")
			assert.Contains(t, stderr, tc.want)
			assert.NotContains(t, stderr, hostCredential)
			assert.NotContains(t, h.asked(), "publish")
			_, err := os.Stat(artifactPath)
			assert.NoError(t, err, "the review is recorded, though not published")
		})
	}
}

func TestSurface_APublicationThatFailsIsRetriedOnlyAsTheProtocolAllows(t *testing.T) {
	couldNotPublish := func(published, retryable bool) error {
		data, _ := json.Marshal(map[string]bool{"published": published, "retryable": retryable})
		return &jsonrpc.Error{Code: surfacev1.CodeCouldNotPublish, Message: "the host failed", Data: data}
	}
	const published = "the review is published, but an action it called for, or keeping its record, failed: "
	for name, tc := range map[string]struct {
		first     error
		moves     bool
		code      int
		asks      int
		publishes int
		want      string
	}{
		"nothing visible, and trying again may help":      {couldNotPublish(false, true), false, 0, 2, 2, ""},
		"nothing visible, and trying again will not":      {couldNotPublish(false, false), false, 1, 1, 1, "could not publish: the host failed"},
		"visible, and its record is kept on trying again": {couldNotPublish(true, true), false, 0, 2, 2, ""},
		"visible, and trying again will not help":         {couldNotPublish(true, false), false, 1, 1, 1, published},
		"visible, and the change moves before the retry":  {couldNotPublish(true, true), true, 1, 2, 1, published},
	} {
		t.Run(name, func(t *testing.T) {
			_, settingsPath, change := onTheHost(t)
			h := hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize: result(declaringEverything),
				surfacev1.MethodReadChange: readChange(change),
				surfacev1.MethodStillStands: func(attempt int) (string, error) {
					if tc.moves && attempt > 1 {
						return `{"stands":false}`, nil
					}
					return stands(change)(attempt)
				},
				surfacev1.MethodPublish: func(attempt int) (string, error) {
					if attempt == 1 {
						return "", tc.first
					}
					return `{"threads":[]}`, nil
				},
			})

			code, _, stderr := reviewOnHost(t, settingsPath, answering(t), h)

			assert.Equal(t, tc.code, code, stderr)
			if tc.want != "" {
				assert.Contains(t, stderr, tc.want)
			}
			publishes := h.sent("publish")
			require.Len(t, publishes, tc.publishes)
			assert.Len(t, h.sent("still_stands"), tc.asks, "the change is asked after just before each attempt")
			assert.NotContains(t, stderr, "outdated and was not published")
			assert.Equal(t, publishes[0]["key"], publishes[len(publishes)-1]["key"], "a retry carries the same key")
		})
	}
}

// What a later review may trust of this one is the artifact itself, kept by
// the surface, so it crosses whole wherever the surface keeps a record.
func TestSurface_TheArtifactIsSealedAsTheRecordOnlyWhereTheSurfaceKeepsOne(t *testing.T) {
	for name, tc := range map[string]struct {
		declared string
		kept     bool
	}{
		"a surface that keeps a record": {`{"version":"1.0-draft","capabilities":{"record":true}}`, true},
		"one that keeps none":           {`{"version":"1.0-draft","capabilities":{}}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			_, settingsPath, change := onTheHost(t)
			h := hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize:  result(tc.declared),
				surfacev1.MethodReadChange:  readChange(change),
				surfacev1.MethodReadRecord:  result(`{}`),
				surfacev1.MethodStillStands: stands(change),
				surfacev1.MethodPublish:     result(`{"threads":[]}`),
			})
			artifactPath := filepath.Join(t.TempDir(), "review.json")

			code, _, stderr := reviewOnHost(t, settingsPath, answering(t), h, "--artifact", artifactPath)

			require.Equal(t, 0, code, stderr)
			record, sent := h.sent("publish")[0]["record"]
			require.Equal(t, tc.kept, sent)
			if !tc.kept {
				return
			}
			sealed, named := strings.CutPrefix(record.(string), "1.")
			require.True(t, named, "the sealed form names its own version")
			opened, err := gzip.NewReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(sealed)))
			require.NoError(t, err)
			artifact, err := io.ReadAll(opened)
			require.NoError(t, err)
			assert.Equal(t, read(t, filepath.Dir(artifactPath), "review.json"), string(artifact))
		})
	}
}

const keepsThreads = `{"record":true,"threads":{"lines":true,"replies":true},"previous_review":true}`

// Runs a first review with one finding on a surface that keeps records, then
// adds a commit.
func recordedThenMoved(t *testing.T) (settingsPath, record, change string, first review.Artifact) {
	t.Helper()
	return raisedThenMoved(t, review.SeverityAdvisory)
}

func raisedThenMoved(t *testing.T, severity review.Severity) (settingsPath, record, change string, first review.Artifact) {
	t.Helper()
	fixture, settingsPath, record, first := raisedOnHost(t, func(lens review.Lens) inference.Response {
		if lens == review.LensCorrectness {
			return found(string(severity), "app/orders.py", 1, 3)
		}
		return integration_test.Call("finish", `{}`)
	})
	fixture.Write("app/orders.py", "def total(price, quantity):\n    amount = price * quantity\n    return amount  # named\n")
	fixture.Commit("Say the amount is named")
	return settingsPath, record, changeOn(fixture), first
}

// Runs a first review on a surface that keeps records, each lens answering as
// given.
func raisedOnHost(t *testing.T, answers func(review.Lens) inference.Response) (fixture *integration_test.Repository, settingsPath, record string, first review.Artifact) {
	t.Helper()
	fixture, settingsPath, change := onTheHost(t)
	h := keepingRecords(t, change, result(`{}`))
	m := integration_test.NewModel(t, integration_test.Script{
		Lens: func(lens review.Lens, _ review.PartitionID, _ integration_test.Turn) inference.Response {
			return answers(lens)
		},
	})
	artifactPath := filepath.Join(t.TempDir(), "first.json")
	code, _, stderr := reviewOnHost(t, settingsPath, m.Provider, h, "--artifact", artifactPath)
	require.Equal(t, 0, code, stderr)
	return fixture, settingsPath, h.sent("publish")[0]["record"].(string), writtenArtifact(t, artifactPath)
}

func keepingRecords(t *testing.T, change string, readRecord answer) *host {
	t.Helper()
	return hostAnswering(t, map[string]answer{
		surfacev1.MethodInitialize:  result(`{"version":"1.0-draft","capabilities":{"reads":{"issues":true},"record":true}}`),
		surfacev1.MethodReadChange:  readChange(change),
		surfacev1.MethodReadRecord:  readRecord,
		surfacev1.MethodStillStands: stands(change),
		surfacev1.MethodPublish:     result(`{"threads":[]}`),
	})
}

func kept(record string) answer { return result(`{"record":"` + record + `"}`) }

func TestSurface_ASecondReviewReadsTheFirstsRecordAndNarrows(t *testing.T) {
	settingsPath, record, change, first := recordedThenMoved(t)
	require.Len(t, first.Findings, 1)
	h := keepingRecords(t, change, kept(record))
	artifactPath := filepath.Join(t.TempDir(), "second.json")

	code, _, stderr := reviewOnHost(t, settingsPath, integration_test.NewModel(t, integration_test.Script{}).Provider, h, "--artifact", artifactPath)

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, []string{"initialize", "read_change", "read_record", "still_stands", "read_record", "publish"}, h.asked())
	second := writtenArtifact(t, artifactPath)
	assert.Equal(t, review.ScopeDelta, second.Plan.Scope)
	assert.Equal(t, first.Change.Standing.Head, second.Plan.Since)
	require.Len(t, second.Plan.Partitions, 1)
	assert.Equal(t, []string{"app/orders.py"}, pathsOf(second.Plan.Partitions[0].Hunks), "only the new commit's hunk is examined anew")
	assert.Equal(t, []review.Finding{stillHolding(first.Findings[0], string(second.Change.Standing.Head))}, second.Findings, "the earlier finding is carried and re-checked")
	published := h.sent("publish")[0]
	carried := published["review"].(map[string]any)["findings"].([]any)[0].(map[string]any)
	assert.Equal(t, string(first.Findings[0].ID), carried["id"])
	assert.Equal(t, string(first.Change.Standing.Head), carried["raised_at"])
	assert.NotEqual(t, record, published["record"], "the second review leaves a record of its own")
}

func TestSurface_ARecordThatCannotBeUsedWidensTheReview(t *testing.T) {
	for name, keeping := range map[string]func(t *testing.T, record string, first review.Artifact) answer{
		"none kept":               func(*testing.T, string, review.Artifact) answer { return result(`{}`) },
		"damaged":                 func(_ *testing.T, record string, _ review.Artifact) answer { return kept(record[:len(record)-8]) },
		"sealed by a later Panel": func(_ *testing.T, record string, _ review.Artifact) answer { return kept("2" + record[1:]) },
		"of another repository": func(t *testing.T, _ string, first review.Artifact) answer {
			first.Change.Repository = "acme/billing"
			return kept(sealedAs(t, first))
		},
	} {
		t.Run(name, func(t *testing.T) {
			settingsPath, record, change, first := recordedThenMoved(t)
			// Threads are declared too, and never asked for: with no record there
			// is no finding to look for in them.
			h := hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize:  result(`{"version":"1.0-draft","capabilities":` + keepsThreads + `}`),
				surfacev1.MethodReadChange:  readChange(change),
				surfacev1.MethodReadRecord:  keeping(t, record, first),
				surfacev1.MethodStillStands: stands(change),
				surfacev1.MethodPublish:     result(`{"threads":[]}`),
			})
			artifactPath := filepath.Join(t.TempDir(), "second.json")

			code, _, stderr := reviewOnHost(t, settingsPath, integration_test.NewModel(t, integration_test.Script{}).Provider, h, "--artifact", artifactPath)

			require.Equal(t, 0, code, stderr)
			second := writtenArtifact(t, artifactPath)
			assert.Equal(t, review.ScopeWhole, second.Plan.Scope)
			assert.Empty(t, second.Findings)
			assert.Len(t, h.sent("publish"), 1)
		})
	}
}

func sealedAs(t *testing.T, artifact review.Artifact) string {
	t.Helper()
	encoded, err := artifact.Encoded()
	require.NoError(t, err)
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	_, err = writer.Write(encoded)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return "1." + base64.StdEncoding.EncodeToString(packed.Bytes())
}

func TestSurface_ARecordThatCouldNotBeReadFailsTheReviewBeforeAnythingIsSpent(t *testing.T) {
	_, settingsPath, change := onTheHost(t)
	h := keepingRecords(t, change, func(int) (string, error) {
		return "", &jsonrpc.Error{Code: surfacev1.CodeCouldNotRead, Message: "502 Bad Gateway", Data: json.RawMessage(`{"retryable":true}`)}
	})

	code, _, stderr := reviewOnHost(t, settingsPath, inference.NewMockProvider(t), h)

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "panel: the surface's record of the last review could not be read: ")
	assert.Equal(t, []string{"initialize", "read_change", "read_record"}, h.asked())
}

func TestSurface_AFindingWhoseThreadAnotherPersonResolvedIsClosedAtTheNextReview(t *testing.T) {
	// Each case records a first review of its own: transcripts are named by the
	// second, so two reviews of one head cannot share a directory.
	review2 := func(t *testing.T, readPrevious func(finding review.FindingID) answer) (*host, review.Artifact, int, string, string) {
		settingsPath, record, change, first := recordedThenMoved(t)
		h := hostAnswering(t, map[string]answer{
			surfacev1.MethodInitialize:   result(`{"version":"1.0-draft","capabilities":` + keepsThreads + `}`),
			surfacev1.MethodReadChange:   readChange(change),
			surfacev1.MethodReadRecord:   kept(record),
			surfacev1.MethodReadPrevious: readPrevious(first.Findings[0].ID),
			surfacev1.MethodStillStands:  stands(change),
			surfacev1.MethodPublish:      result(`{"threads":[]}`),
		})
		artifactPath := filepath.Join(t.TempDir(), "second.json")
		code, _, stderr := reviewOnHost(t, settingsPath, integration_test.NewModel(t, integration_test.Script{}).Provider, h, "--artifact", artifactPath)
		return h, first, code, stderr, artifactPath
	}
	resolvedBy := func(who string) func(review.FindingID) answer {
		return func(finding review.FindingID) answer {
			return result(`{"threads":[{"thread":"T1","finding":"` + string(finding) + `","resolved_by":"` + who + `","resolver":"someone"}]}`)
		}
	}

	t.Run("another person", func(t *testing.T) {
		h, first, code, stderr, artifactPath := review2(t, resolvedBy("person"))

		require.Equal(t, 0, code, stderr)
		assert.Equal(t, []string{"initialize", "read_change", "read_record", "read_previous", "still_stands", "read_record", "publish"}, h.asked())
		second := writtenArtifact(t, artifactPath)
		assert.Equal(t, review.OutcomeApprovableClean, second.Verdict.Outcome)
		assert.Equal(t, &review.Closure{Cause: review.ClosureResolvedByPerson, By: "someone", At: second.Change.Standing.Head}, second.Findings[0].Closure)
		assert.Empty(t, second.Findings[0].Rechecks, "a finding a person closed is not re-checked")
		published := h.sent("publish")[0]["review"].(map[string]any)
		assert.Empty(t, published["findings"])
		closed := published["closed"].([]any)[0].(map[string]any)
		assert.Equal(t, []any{string(first.Findings[0].ID), "resolved_by_person", "someone"}, []any{closed["id"], closed["cause"], closed["by"]})
	})

	for who, reopened := range map[string]bool{"the change's author": true, "a program": false} {
		t.Run(who, func(t *testing.T) {
			h, first, code, stderr, artifactPath := review2(t, resolvedBy(map[bool]string{true: "author", false: "program"}[reopened]))

			require.Equal(t, 0, code, stderr)
			second := writtenArtifact(t, artifactPath)
			assert.Equal(t, review.OutcomeApprovableWithAdvisories, second.Verdict.Outcome)
			want := stillHolding(first.Findings[0], string(second.Change.Standing.Head))
			want.Reopen = reopened
			assert.Equal(t, []review.Finding{want}, second.Findings, "it is re-checked, and still open")
			published := h.sent("publish")[0]["review"].(map[string]any)["findings"].([]any)[0].(map[string]any)
			if reopened {
				assert.Equal(t, []any{true, integration_test.StillThere}, []any{published["reopen"], published["reason"]}, "its thread is reopened with the re-check's reason")
			} else {
				assert.NotContains(t, published, "reopen", "a thread a program resolved is left as it is")
			}
		})
	}

	t.Run("nobody, and its thread is gone", func(t *testing.T) {
		h, first, code, stderr, artifactPath := review2(t, func(review.FindingID) answer { return result(`{"threads":[]}`) })

		require.Equal(t, 0, code, stderr)
		second := writtenArtifact(t, artifactPath)
		assert.Equal(t, review.OutcomeApprovableWithAdvisories, second.Verdict.Outcome)
		assert.Equal(t, review.ScopeDelta, second.Plan.Scope, "a deleted thread does not widen the review")
		assert.Equal(t, []review.Finding{stillHolding(first.Findings[0], string(second.Change.Standing.Head))}, second.Findings, "it is re-checked, and still open")
		published := h.sent("publish")[0]["review"].(map[string]any)["findings"].([]any)
		require.Len(t, published, 1)
		assert.Equal(t, string(first.Findings[0].ID), published[0].(map[string]any)["id"], "under its own id, so the adapter opens a new thread for it")
	})

	t.Run("the threads cannot be read", func(t *testing.T) {
		h, _, code, stderr, _ := review2(t, func(review.FindingID) answer {
			return func(int) (string, error) {
				return "", &jsonrpc.Error{Code: surfacev1.CodeCouldNotRead, Message: "502 Bad Gateway", Data: json.RawMessage(`{"retryable":true}`)}
			}
		})

		assert.Equal(t, 1, code)
		assert.Contains(t, stderr, "reading Panel's threads back from the surface")
		assert.NotContains(t, h.asked(), "publish")
	})
}

// Over unchanged code only holds is possible, so no persona runs for it.
func TestSurface_AnUnmovedChangeReopensAThreadItsAuthorResolvedWithNoPersonaRun(t *testing.T) {
	fixture, settingsPath, record, first := raisedOnHost(t, func(lens review.Lens) inference.Response {
		if lens == review.LensCorrectness {
			return found("advisory", "app/orders.py", 1, 3)
		}
		return integration_test.Call("finish", `{}`)
	})
	require.Len(t, first.Findings, 1)
	change := changeOn(fixture)
	h := hostAnswering(t, map[string]answer{
		surfacev1.MethodInitialize:   result(`{"version":"1.0-draft","capabilities":{"reads":{"issues":true},"record":true,"threads":{"lines":true,"replies":true},"previous_review":true}}`),
		surfacev1.MethodReadChange:   readChange(change),
		surfacev1.MethodReadRecord:   kept(record),
		surfacev1.MethodReadPrevious: result(`{"threads":[{"thread":"T1","finding":"` + string(first.Findings[0].ID) + `","resolved_by":"author","resolver":"ann"}]}`),
		surfacev1.MethodStillStands:  stands(change),
		surfacev1.MethodPublish:      result(`{"threads":[]}`),
	})
	artifactPath := filepath.Join(t.TempDir(), "second.json")

	code, _, stderr := reviewOnHost(t, settingsPath, inference.NewMockProvider(t), h, "--artifact", artifactPath)

	require.Equal(t, 0, code, stderr)
	second := writtenArtifact(t, artifactPath)
	assert.Empty(t, second.Usage)
	require.Len(t, second.Findings, 1)
	assert.True(t, second.Findings[0].Reopen)
	published := h.sent("publish")[0]["review"].(map[string]any)["findings"].([]any)[0].(map[string]any)
	assert.Equal(t, []any{true, first.Findings[0].Substance.Problem}, []any{published["reopen"], published["reason"]}, "never re-checked, it is reopened with its own problem")
}

func TestSurface_AReviewOvertakenByAnotherStartsAgainFromThatOne(t *testing.T) {
	fixture, _, _ := onTheHostWith(t, nil, "")
	oneFinding := integration_test.Script{Lens: func(lens review.Lens, _ review.PartitionID, _ integration_test.Turn) inference.Response {
		if lens == review.LensCorrectness {
			return found("advisory", "app/orders.py", 1, 3)
		}
		return integration_test.Call("finish", `{}`)
	}}
	published := func() string {
		s := &settling{fixture: fixture}
		s.review(t, "", oneFinding)
		return s.record
	}
	first, second := published(), published()
	reading := func(records ...string) answer {
		return func(attempt int) (string, error) {
			if record := records[attempt-1]; record != "" {
				return `{"record":"` + record + `"}`, nil
			}
			return `{}`, nil
		}
	}
	change := changeOn(fixture)

	t.Run("once", func(t *testing.T) {
		h := keepingRecords(t, change, reading("", first, first, first))
		artifactPath := filepath.Join(t.TempDir(), "review.json")

		code, _, stderr := reviewOnHost(t, hostSettings(t, ""), integration_test.NewModel(t, oneFinding).Provider, h, "--artifact", artifactPath)

		require.Equal(t, 0, code, stderr)
		assert.Equal(t, []string{"initialize", "read_change", "read_record", "still_stands", "read_record",
			"read_change", "read_record", "still_stands", "read_record", "publish"}, h.asked())
		overtaking, err := herald.OpenRecord(first)
		require.NoError(t, err)
		artifact := writtenArtifact(t, artifactPath)
		require.Len(t, artifact.Findings, 1, "the same problem is not raised a second time")
		assert.Equal(t, overtaking.Findings[0].ID, artifact.Findings[0].ID)
	})
	t.Run("every time", func(t *testing.T) {
		h := keepingRecords(t, change, reading("", first, first, second, second, first))

		code, _, stderr := reviewOnHost(t, hostSettings(t, ""), integration_test.NewModel(t, oneFinding).Provider, h)

		assert.Equal(t, 1, code)
		assert.Contains(t, stderr, "another review of the change was published while this one ran")
		assert.Empty(t, h.sent("publish"))
	})
}

func TestSurface_ARepliedFindingIsWeighedAtTheNextReview(t *testing.T) {
	const cited = `,"citations":[{"path":"app/orders.py","start_line":2,"end_line":3}]`
	for name, tc := range map[string]struct {
		role, body, answer string
		cause              review.ClosureCause
		by                 string
		outcome            review.Outcome
		says               string
	}{
		"a correction that checks out withdraws it": {"writer", "The caller rounds.", `"result":"withdrawn","reason":"The caller rounds."` + cited,
			review.ClosureWithdrawn, "Panel", review.OutcomeApprovableClean, ""},
		"the author accepts it for a reason Panel confirms": {"author", "Won't fix, the caller rounds.", `"result":"accepted","concurs":true,"reason":"The caller rounds."` + cited,
			review.ClosureAccepted, "jo", review.OutcomeApprovableClean, ""},
		"the author accepts it and Panel cannot confirm why": {"author", "Won't fix, it is rare.", `"result":"accepted","concurs":false,"reason":"The author calls it rare."`,
			review.ClosureAccepted, "jo", review.OutcomeNeedsPerson, ""},
		"an argument that does not stand leaves it open": {"writer", "It is fine.", `"result":"holds","reason":"Nothing rounds it."`,
			"", "", review.OutcomeBlocked, ""},
		"a stranger's reply is not read": {"other", "The caller rounds.", `"result":"withdrawn","reason":"The caller rounds."` + cited,
			"", "", review.OutcomeBlocked, "you were shown no reply or comment that can withdraw it"},
		"a reply too long to show counts for nothing": {"writer", strings.Repeat("The caller rounds. ", 500), `"result":"withdrawn","reason":"The caller rounds."` + cited,
			"", "", review.OutcomeBlocked, "you were shown no reply or comment that can withdraw it"},
	} {
		t.Run(name, func(t *testing.T) {
			settingsPath, record, change, first := raisedThenMoved(t, review.SeverityBlocking)
			finding := first.Findings[0]
			h := hostAnswering(t, map[string]answer{
				surfacev1.MethodInitialize: result(`{"version":"1.0-draft","capabilities":` + keepsThreads + `}`),
				surfacev1.MethodReadChange: readChange(change),
				surfacev1.MethodReadRecord: kept(record),
				surfacev1.MethodReadPrevious: result(`{"threads":[{"thread":"T1","finding":"` + string(finding.ID) + `","replies":[{"id":"2208","by":"jo","role":"` + tc.role +
					`","body":"` + tc.body + `"}]}]}`),
				surfacev1.MethodStillStands: stands(change),
				surfacev1.MethodPublish:     result(`{"threads":[]}`),
			})
			m := integration_test.NewModel(t, integration_test.Script{Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response {
				switch turn.Number {
				case 1:
					return integration_test.Call("read_file", `{"path":"app/orders.py"}`)
				case 2:
					return integration_test.Call("recheck_finding", `{"id":"`+string(finding.ID)+`",`+tc.answer+`}`)
				}
				if tc.says != "" && turn.Number == 3 {
					return integration_test.Call("recheck_finding", `{"id":"`+string(finding.ID)+`","result":"holds"}`)
				}
				return integration_test.Call("finish", `{}`)
			}})
			artifactPath := filepath.Join(t.TempDir(), "second.json")

			code, _, stderr := reviewOnHost(t, settingsPath, m.Provider, h, "--artifact", artifactPath)

			require.Equal(t, 0, code, stderr)
			second := writtenArtifact(t, artifactPath)
			assert.Equal(t, tc.outcome, second.Verdict.Outcome)
			opening := m.Requests(integration_test.RecheckTask(review.LensCorrectness))[0].Opening[1].Text
			published := h.sent("publish")[0]["review"].(map[string]any)
			if tc.says != "" {
				assert.NotContains(t, opening, tc.body)
				told, err := json.Marshal(m.Requests(integration_test.RecheckTask(review.LensCorrectness))[2].Messages)
				require.NoError(t, err)
				assert.Contains(t, string(told), tc.says)
			} else {
				assert.Contains(t, opening, tc.body)
			}
			if tc.cause == "" {
				assert.Nil(t, second.Findings[0].Closure)
				assert.Len(t, published["findings"], 1)
				return
			}
			closure := second.Findings[0].Closure
			require.NotNil(t, closure)
			assert.Equal(t, []any{tc.cause, tc.by}, []any{closure.Cause, closure.By})
			closed := published["closed"].([]any)[0].(map[string]any)
			assert.Equal(t, string(tc.cause), closed["cause"])
			assert.NotEmpty(t, closed["reason"])
			if tc.cause == review.ClosureAccepted {
				assert.Equal(t, closure.Concurs, closed["concurs"])
			}
		})
	}
}

func TestSurface_TheCommentThatAskedIsMarkedBeforeTheReviewAndNeverStopsIt(t *testing.T) {
	const able, unable = `{"acknowledge":true}`, `{}`
	refused := func(int) (string, error) {
		return "", &jsonrpc.Error{Code: surfacev1.CodeNotPermitted, Message: "403 Forbidden"}
	}
	for name, tc := range map[string]struct {
		settings, capabilities string
		request                []string
		marking                answer
		marked                 bool
	}{
		"marked":                     {"", able, []string{"--request", "4051"}, result(`{}`), true},
		"marking it fails":           {"", able, []string{"--request", "4051"}, refused, true},
		"the surface cannot":         {"", unable, []string{"--request", "4051"}, nil, false},
		"the operator turned it off": {"    acknowledge: false\n", able, []string{"--request", "4051"}, nil, false},
		"no comment asked for it":    {"", able, []string{"--request", ""}, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			_, settingsPath, change := onTheHostWith(t, nil, tc.settings)
			answers := map[string]answer{
				surfacev1.MethodInitialize:  result(`{"version":"1.0-draft","capabilities":` + tc.capabilities + `}`),
				surfacev1.MethodReadChange:  readChange(change),
				surfacev1.MethodStillStands: stands(change),
				surfacev1.MethodPublish:     result(`{"threads":[]}`),
			}
			want := []string{"initialize", "read_change", "still_stands", "publish"}
			if tc.marked {
				answers[surfacev1.MethodAcknowledge] = tc.marking
				want = []string{"initialize", "acknowledge", "read_change", "still_stands", "publish"}
			}
			h := hostAnswering(t, answers)

			code, _, stderr := reviewOnHost(t, settingsPath, integration_test.NewModel(t, integration_test.Script{}).Provider, h, tc.request...)

			require.Equal(t, 0, code, stderr)
			assert.Equal(t, want, h.asked())
			if tc.marked {
				assert.Equal(t, []map[string]any{{"request": "4051"}}, h.sent("acknowledge"))
			}
		})
	}
}
