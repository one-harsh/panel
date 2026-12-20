package seeded

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/gate"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/inference/messages"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/settings"
)

// Runs every case, or the one PANEL_SEEDED_CASE names, PANEL_SEEDED_RUNS
// times each, and leaves a report, each artifact and each transcript under
// PANEL_SEEDED_OUT. A miss is a result: only a review Panel cannot complete
// fails the run.
func TestSeeded(t *testing.T) {
	if os.Getenv("PANEL_SEEDED") == "" {
		t.Skip("set PANEL_SEEDED to measure reviews against a real model; every run costs money")
	}
	path, err := settings.Locate("", settings.OS{})
	require.NoError(t, err)
	operator, err := settings.Load(path, settings.OS{})
	require.NoError(t, err)
	out := os.Getenv("PANEL_SEEDED_OUT")
	require.NotEmpty(t, out, "PANEL_SEEDED_OUT names where a run's report goes")
	runs := 1
	if given := os.Getenv("PANEL_SEEDED_RUNS"); given != "" {
		runs, err = strconv.Atoi(given)
		require.NoError(t, err)
		require.Positive(t, runs)
	}
	only := os.Getenv("PANEL_SEEDED_CASE")

	started := time.Now().UTC()
	dir := filepath.Join(out, started.Format("20060102T150405Z")+"-"+operator.Model.Name)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	declared := operator.Providers[operator.Model.Provider]
	provider := messages.New(messages.NewSender(messages.Config{BaseURL: declared.BaseURL, APIKey: declared.Credential.Reveal()}), logging.Nop())

	cases, err := os.ReadDir("testdata")
	require.NoError(t, err)
	report := Report{Model: operator.Model.Name, Started: started}
	for _, entry := range cases {
		if !entry.IsDir() || (only != "" && entry.Name() != only) {
			continue
		}
		expect := loadExpect(t, entry.Name())
		for repetition := 1; repetition <= runs; repetition++ {
			report.Runs = append(report.Runs, runCase(t, provider, operator, entry.Name(), repetition, expect, dir))
		}
	}
	require.NotEmpty(t, report.Runs, "no case is named %q", only)

	encoded, err := json.MarshalIndent(report, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "report.json"), append(encoded, '\n'), 0o600))
	fmt.Printf("\n%s\n\nreport: %s\n", Summary(report), filepath.Join(dir, "report.json"))
}

func loadExpect(t *testing.T, name string) Expect {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name, "expect.yaml"))
	require.NoError(t, err)
	var expect Expect
	decoder := yaml.NewDecoder(strings.NewReader(string(content)))
	decoder.KnownFields(true)
	require.NoError(t, decoder.Decode(&expect), name)
	return expect
}

func runCase(t *testing.T, provider inference.Provider, operator settings.Settings, name string, repetition int, expect Expect, dir string) Run {
	t.Helper()
	run := Run{Case: name, Repetition: repetition}
	fixture, standing := changeOf(t, name, expect)
	stem := filepath.Join(dir, fmt.Sprintf("%s-%d", name, repetition))
	transcript, err := persona.CreateTranscriptFile(stem + ".jsonl")
	require.NoError(t, err)

	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	reviewer := convener.New(convener.Config{
		Runner:        persona.NewRunner(provider, transcript, logging.Nop()),
		Gate:          gate.Gate{},
		Reader:        reader,
		Model:         operator.Model,
		Budget:        operator.Budget,
		CacheLifetime: operator.Providers[operator.Model.Provider].CacheLifetime,
		OutputCeiling: operator.Providers[operator.Model.Provider].MaxOutputTokens,
		Operator:      operator.Rules,
		Logger:        logging.Nop(),
	})
	began := time.Now()
	artifact, err := reviewer.Review(t.Context(), convener.Request{
		Change:       review.Change{Repository: name, Standing: standing, Description: expect.Description},
		BaseRevision: standing.MergeBase,
	})
	run.Seconds = time.Since(began).Seconds()
	require.NoError(t, transcript.Close())
	if recorded, readErr := os.ReadFile(stem + ".jsonl"); readErr == nil {
		run.Refusals = Refusals(recorded)
	}
	if err != nil {
		t.Errorf("%s, run %d: Panel did not complete the review: %v", name, repetition, err)
		run.Error = err.Error()
		return run
	}

	encoded, err := json.MarshalIndent(artifact, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(stem+".json", append(encoded, '\n'), 0o600))
	judged := Judge(artifact, expect)
	run.Judged, run.Usage = &judged, artifact.Usage
	return run
}

// The case's base committed on main, and its change on a branch off it.
func changeOf(t *testing.T, name string, expect Expect) (*integration_test.Repository, review.Standing) {
	t.Helper()
	fixture := integration_test.NewRepository(t)
	writeTree(t, fixture, filepath.Join("testdata", name, "base"))
	base := review.Revision(fixture.Commit("base"))
	fixture.Git("checkout", "--quiet", "-b", "change")
	writeTree(t, fixture, filepath.Join("testdata", name, "change"))
	for _, removed := range expect.Removed {
		fixture.Git("rm", "--quiet", removed)
	}
	head := review.Revision(fixture.Commit("change under review"))
	return fixture, review.Standing{Head: head, MergeBase: base, Target: "main"}
}

func writeTree(t *testing.T, fixture *integration_test.Repository, root string) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		fixture.Write(filepath.ToSlash(relative), string(content))
		return nil
	}))
}
