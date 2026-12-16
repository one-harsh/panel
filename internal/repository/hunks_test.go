package repository

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/review"
)

func lines(all ...string) string { return strings.Join(all, "\n") + "\n" }

func TestParseHunks_EveryChangedRegionIsAHunk(t *testing.T) {
	cases := map[string]struct {
		diff string
		want []review.Hunk
	}{
		"a modified file with two regions": {
			lines(
				"diff --git a/main.go b/main.go",
				"index 1111111..2222222 100644",
				"--- a/main.go",
				"+++ b/main.go",
				"@@ -3 +3,2 @@ func main() {",
				"-old",
				"+new",
				"+more",
				"@@ -10,2 +11,0 @@",
				"-gone",
				"-gone too",
			),
			[]review.Hunk{
				{Path: "main.go", OldStart: 3, OldLines: 1, NewStart: 3, NewLines: 2},
				{Path: "main.go", OldStart: 10, OldLines: 2, NewStart: 11, NewLines: 0},
			},
		},
		"a new file": {
			lines(
				"diff --git a/new.go b/new.go",
				"new file mode 100644",
				"--- /dev/null",
				"+++ b/new.go",
				"@@ -0,0 +1,2 @@",
				"+a",
				"+b",
			),
			[]review.Hunk{{Path: "new.go", NewStart: 1, NewLines: 2}},
		},
		"a deleted file keeps its old path": {
			lines(
				"diff --git a/old.go b/old.go",
				"deleted file mode 100644",
				"--- a/old.go",
				"+++ /dev/null",
				"@@ -1,2 +0,0 @@",
				"-a",
				"-b",
			),
			[]review.Hunk{{Path: "old.go", OldStart: 1, OldLines: 2}},
		},
		"a renamed and edited file takes its new path and keeps its old": {
			lines(
				"diff --git a/before.go b/after.go",
				"similarity index 90%",
				"rename from before.go",
				"rename to after.go",
				"--- a/before.go",
				"+++ b/after.go",
				"@@ -1 +1 @@",
				"-x",
				"+y",
			),
			[]review.Hunk{{Path: "after.go", OldPath: "before.go", OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1}},
		},
		"a path with a space": {
			lines(
				"diff --git a/my file.go b/my file.go",
				"--- a/my file.go\t",
				"+++ b/my file.go\t",
				"@@ -1 +1 @@",
				"-x",
				"+y",
			),
			[]review.Hunk{{Path: "my file.go", OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1}},
		},
		"a quoted path": {
			lines(
				`diff --git "a/tab\there.go" "b/tab\there.go"`,
				`--- "a/tab\there.go"`,
				`+++ "b/tab\there.go"`,
				"@@ -1 +1 @@",
				"-x",
				"+y",
			),
			[]review.Hunk{{Path: "tab\there.go", OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1}},
		},
		"changed lines that look like headers": {
			lines(
				"diff --git a/notes.md b/notes.md",
				"--- a/notes.md",
				"+++ b/notes.md",
				"@@ -1,2 +1,2 @@",
				"--- an old rule",
				"-diff --git a/x b/x",
				"+++ a new rule",
				"+@@ -9 +9 @@ not a header",
				"diff --git a/next.go b/next.go",
				"--- a/next.go",
				"+++ b/next.go",
				"@@ -4 +4 @@",
				"-x",
				"+y",
			),
			[]review.Hunk{
				{Path: "notes.md", OldStart: 1, OldLines: 2, NewStart: 1, NewLines: 2},
				{Path: "next.go", OldStart: 4, OldLines: 1, NewStart: 4, NewLines: 1},
			},
		},
		"a missing final newline is not a changed line": {
			lines(
				"diff --git a/a.txt b/a.txt",
				"--- a/a.txt",
				"+++ b/a.txt",
				"@@ -1 +1 @@",
				"-x",
				`\ No newline at end of file`,
				"+y",
				`\ No newline at end of file`,
				"diff --git a/b.txt b/b.txt",
				"--- a/b.txt",
				"+++ b/b.txt",
				"@@ -2 +2 @@",
				"-x",
				"+y",
			),
			[]review.Hunk{
				{Path: "a.txt", OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1},
				{Path: "b.txt", OldStart: 2, OldLines: 1, NewStart: 2, NewLines: 1},
			},
		},
		"nothing changed": {"", nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			hunks, err := parseHunks(tc.diff)

			require.NoError(t, err)
			assert.Equal(t, tc.want, hunks)
		})
	}
}

// Nothing is silently lost.
func TestParseHunks_AFileThatChangedWithoutAChangedLineIsStillAccountedFor(t *testing.T) {
	cases := map[string]struct {
		diff string
		want string
	}{
		"a pure rename": {
			lines(
				"diff --git a/before.go b/after.go",
				"similarity index 100%",
				"rename from before.go",
				"rename to after.go",
			),
			"after.go",
		},
		"a binary changed in place": {
			lines(
				"diff --git a/logo.png b/logo.png",
				"index 1111111..2222222 100644",
				"Binary files a/logo.png and b/logo.png differ",
			),
			"logo.png",
		},
		"a binary with a quoted name": {
			lines(
				`diff --git "a/caf\303\251.png" "b/caf\303\251.png"`,
				`Binary files "a/caf\303\251.png" and "b/caf\303\251.png" differ`,
			),
			"café.png",
		},
		"a mode change": {
			lines(
				"diff --git a/run.sh b/run.sh",
				"old mode 100644",
				"new mode 100755",
			),
			"run.sh",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			hunks, err := parseHunks(tc.diff)

			require.NoError(t, err)
			require.Len(t, hunks, 1)
			assert.Equal(t, tc.want, hunks[0].Path)
			assert.Zero(t, hunks[0].OldStart+hunks[0].OldLines+hunks[0].NewStart+hunks[0].NewLines)
		})
	}
}

// Rules that match paths match a renamed file's old one too, so moving a file
// does not take it out from under them.
func TestParseHunks_ARenamedFileKeepsItsOldPath(t *testing.T) {
	hunks, err := parseHunks(lines(
		"diff --git a/auth/before.go b/after.go",
		"similarity index 100%",
		"rename from auth/before.go",
		"rename to after.go",
		"diff --git a/added.go b/added.go",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/added.go",
		"@@ -0,0 +1 @@",
		"+x",
		"diff --git a/gone.go b/gone.go",
		"deleted file mode 100644",
		"--- a/gone.go",
		"+++ /dev/null",
		"@@ -1 +0,0 @@",
		"-x",
		"diff --git a/src.go b/dup.go",
		"similarity index 90%",
		"copy from src.go",
		"copy to dup.go",
		"--- a/src.go",
		"+++ b/dup.go",
		"@@ -1 +1 @@",
		"-x",
		"+y",
	))

	require.NoError(t, err)
	assert.Equal(t, []review.Hunk{
		{Path: "after.go", OldPath: "auth/before.go"},
		{Path: "added.go", NewStart: 1, NewLines: 1},
		{Path: "gone.go", OldStart: 1, OldLines: 1},
		{Path: "dup.go", OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1},
	}, hunks, "only what git says was renamed has an old path of its own")
}

func TestParseHunks_AHeaderItCannotReadIsAnError(t *testing.T) {
	for name, header := range map[string]string{
		"no ranges":            "@@ @@",
		"a range not a number": "@@ -x +1 @@",
		"a count not a number": "@@ -1,y +1 @@",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseHunks(lines("diff --git a/a.go b/a.go", "--- a/a.go", "+++ b/a.go", header))

			assert.ErrorContains(t, err, "hunk header")
		})
	}
}

func TestParseHunks_APathItCannotReadIsAnError(t *testing.T) {
	for name, line := range map[string]string{
		"the old side":        `--- "a/unterminated`,
		"the new side":        `+++ "b/unterminated`,
		"a rename":            `rename to "unterminated`,
		"a rename's old path": `rename from "unterminated`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseHunks(lines("diff --git a/a.go b/a.go", line))

			assert.ErrorContains(t, err, "quoted path")
		})
	}
}

// Nothing is silently lost.
func TestParseHunks_UnchangedLinesInsideAHunkDoNotHideTheNextFile(t *testing.T) {
	diff := lines(
		"diff --git a/near.txt b/near.txt",
		"--- a/near.txt",
		"+++ b/near.txt",
		"@@ -1,4 +1,4 @@",
		"-a",
		"+A",
		" b",
		"",
		"-d",
		"+D",
		"diff --git a/next.txt b/next.txt",
		"--- a/next.txt",
		"+++ b/next.txt",
		"@@ -1 +1 @@",
		"-x",
		"+y",
	)

	hunks, err := parseHunks(diff)

	require.NoError(t, err)
	assert.Equal(t, []review.Hunk{
		{Path: "near.txt", OldStart: 1, OldLines: 4, NewStart: 1, NewLines: 4},
		{Path: "next.txt", OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1},
	}, hunks)
}

func TestParseHunks_ACopiedFileTakesItsNewPath(t *testing.T) {
	hunks, err := parseHunks(lines(
		"diff --git a/original.go b/copy.go",
		"similarity index 100%",
		"copy from original.go",
		"copy to copy.go",
	))

	require.NoError(t, err)
	assert.Equal(t, []review.Hunk{{Path: "copy.go"}}, hunks)
}

func TestParseHunks_ADiffItCannotAccountForIsAnError(t *testing.T) {
	cases := map[string]struct {
		diff string
		want string
	}{
		"a changed file it cannot name": {
			lines("diff --git a/one.go b/two.go"),
			"does not say which",
		},
		"a hunk longer than its header": {
			lines("diff --git a/a.go b/a.go", "--- a/a.go", "+++ b/a.go", "@@ -1 +1,2 @@", "-x", "-y", "+z"),
			"more lines than its header",
		},
		"a diff cut short": {
			"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@\n-x",
			"ends inside a hunk",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parseHunks(tc.diff)

			assert.ErrorContains(t, err, tc.want)
		})
	}
}
