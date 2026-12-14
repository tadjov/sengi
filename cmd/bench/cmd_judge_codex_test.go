package main

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tadjov/sengi/internal/bench/meta"
)

// gradingCodexCLI is a fake codex binary on a ChatGPT login that grades every
// doc 2. A request holding the text in its fail-title file fails its turn, one
// holding the text in tool-title runs a command first, and every turn fails
// once a limit file exists; each exec call adds a line to turns.
type gradingCodexCLI struct {
	path string
}

func newGradingCodexCLI(t *testing.T) gradingCodexCLI {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake binary is a POSIX shell script")
	}
	script := `#!/bin/sh
dir=$(dirname "$0")
case "$1" in
--version) echo "codex-cli 0.146.0"; exit 0 ;;
login) echo "Logged in using ChatGPT" >&2; exit 0 ;;
debug) echo '{"models":[{"slug":"gpt-5.6-luna","supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"}]}]}'; exit 0 ;;
esac
request=$(cat)
echo turn >> "$dir/turns"
holds() { [ -e "$dir/$1" ] && case "$request" in *"$(cat "$dir/$1")"*) return 0 ;; esac; return 1; }
echo '{"type":"turn.started"}'
if [ -e "$dir/limit" ] || holds fail-title; then
  echo '{"type":"turn.failed","error":{"message":"usage limit reached"}}'
  exit 1
fi
if holds tool-title; then
  echo '{"type":"item.completed","item":{"id":"item_0","type":"command_execution","command":"ls","aggregated_output":"","exit_code":0,"status":"completed"}}'
fi
id=$(printf '%s' "$request" | grep -oE '[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}' | head -1)
printf '{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"{\\"doc_id\\":\\"%s\\",\\"grade\\":2}"}}\n' "$id"
echo '{"type":"turn.completed","usage":{"input_tokens":1522,"output_tokens":9}}'
`
	path := filepath.Join(t.TempDir(), "codex")
	require.NoError(t, os.WriteFile(path, []byte(script), 0o755))
	return gradingCodexCLI{path: path}
}

func (c gradingCodexCLI) set(t *testing.T, name, text string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(c.path), name), []byte(text), 0o644))
}

func (c gradingCodexCLI) clear(t *testing.T, name string) {
	t.Helper()
	require.NoError(t, os.Remove(filepath.Join(filepath.Dir(c.path), name)))
}

func (c gradingCodexCLI) turns(t *testing.T) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(c.path), "turns"))
	if os.IsNotExist(err) {
		return 0
	}
	require.NoError(t, err)
	return strings.Count(string(raw), "\n")
}

func (c gradingCodexCLI) args(extra ...string) []string {
	return append([]string{"--strategy", "llm", "--provider", "codex-cli", "--cli-binary", c.path}, extra...)
}

func TestJudge_CodexCLIGradesIntoItsOwnSet(t *testing.T) {
	cli := newGradingCodexCLI(t)
	fx := newJudgeFixture(t, "climate change", "climate change summit", "climate report", "climate deal")

	require.NoError(t, fx.judge(t, cli.args("--model", "gpt-5.6-luna")...))

	jf := fx.annotations(t, "codex-cli")
	judge := jf.Judge()
	assert.Equal(t, "codex-cli", judge.Provider)
	assert.Equal(t, "gpt-5.6-luna", judge.Model, "the id as given")
	assert.Equal(t, "low", judge.Effort)
	assert.Equal(t, "unverified", judge.ServingModel)
	assert.Contains(t, judge.Invocation, "codex-cli 0.146.0")
	assert.Equal(t, []int{2, 2, 2}, slices.Collect(maps.Values(gradesByQuery(jf)["q1"])))
	assert.NoFileExists(t, filepath.Join(fx.track, "trec", "annotations.claude-cli.yaml"))
}

// The flag's default is a claude id, so codex-cli takes no model unless one is named.
func TestJudge_CodexCLIRefusesToStartBeforeAnyGrade(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		message string
	}{
		{name: "an omitted --model", message: "--model"},
		{name: "a claude model", args: []string{"--model", "claude-sonnet-5-5"}, message: "--model"},
		{name: "a claude alias", args: []string{"--model", "sonnet"}, message: "--model"},
		{name: "an effort the model does not take", args: []string{"--model", "gpt-5.6-luna", "--effort", "max"}, message: "--effort"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cli := newGradingCodexCLI(t)
			fx := newJudgeFixture(t, "climate change", "climate change summit")

			err := fx.judge(t, cli.args(tt.args...)...)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.message)
			assert.Zero(t, cli.turns(t))
			assert.NoFileExists(t, filepath.Join(fx.track, "trec", "annotations.codex-cli.yaml"))
		})
	}
}

// A set graded over several runs mixes days, and the same judge drifts
// between days, so the file names each run.
func TestJudge_ResumedRunAddsASession(t *testing.T) {
	cli := newGradingCodexCLI(t)
	fx := newJudgeFixture(t, "climate change", "climate change summit", "climate report", "climate deal")
	cli.set(t, "fail-title", "climate report")

	require.Error(t, fx.judge(t, cli.args("--model", "gpt-5.6-luna")...), "one doc is left unjudged")
	first := fx.annotations(t, "codex-cli").Meta.Sessions
	cli.clear(t, "fail-title")
	require.NoError(t, fx.judge(t, cli.args("--model", "gpt-5.6-luna", "--resume")...))

	require.Len(t, first, 1)
	assert.Equal(t, 2, first[0].Grades)
	sessions := fx.annotations(t, "codex-cli").Meta.Sessions
	require.Len(t, sessions, 2)
	assert.Equal(t, first[0], sessions[0], "the earlier session is kept as it was written")
	assert.Equal(t, 1, sessions[1].Grades, "only the doc the first run left")
	for _, session := range sessions {
		assert.Equal(t, "codex-cli 0.146.0", session.CLIVersion)
		assert.False(t, session.EndedAt.Before(session.StartedAt))
	}
}

func TestJudge_EveryJudgeRecordsItsSessions(t *testing.T) {
	fx := newJudgeFixture(t, "climate change", "climate change summit", "climate report")

	require.NoError(t, fx.judge(t, "--strategy", "keyword"))
	require.NoError(t, fx.judge(t, "--strategy", "keyword", "--resume"))

	sessions := fx.annotations(t, "keyword").Meta.Sessions
	require.Len(t, sessions, 2)
	assert.Equal(t, 2, sessions[0].Grades)
	assert.Zero(t, sessions[1].Grades, "the resumed run found nothing left to grade")
	assert.Empty(t, sessions[0].CLIVersion, "the keyword judge runs no CLI")

	t.Run("a run without --resume starts the file over", func(t *testing.T) {
		require.NoError(t, fx.judge(t, "--strategy", "keyword"))

		assert.Len(t, fx.annotations(t, "keyword").Meta.Sessions, 1)
	})
}

func TestJudge_CodexCLITurnThatCalledAToolIsLeftUnjudgedAndCounted(t *testing.T) {
	cli := newGradingCodexCLI(t)
	fx := newJudgeFixture(t, "climate change", "climate change summit", "climate report", "climate deal")
	cli.set(t, "tool-title", "climate report")

	out, err := fx.judgeOutput(t, cli.args("--model", "gpt-5.6-luna", "--allow-unjudged")...)

	require.NoError(t, err)
	assert.Contains(t, out, "1 turn called a tool")
	graded, unjudged := fx.annotations(t, "codex-cli").GradeCounts()
	assert.Equal(t, 2, graded)
	assert.Equal(t, 1, unjudged)
}

// At the plan's usage limit every turn fails; the run stops instead of
// walking the rest of the pool, and --resume picks it up after the reset.
func TestJudge_CodexCLIStopsWhenTurnsKeepFailing(t *testing.T) {
	cli := newGradingCodexCLI(t)
	titles := make([]string, 40)
	for i := range titles {
		titles[i] = fmt.Sprintf("climate report %d", i)
	}
	fx := newJudgeFixture(t, "climate change", titles...)
	cli.set(t, "limit", "")

	err := fx.judge(t, cli.args("--model", "gpt-5.6-luna", "--concurrency", "1", "--allow-unjudged")...)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "--resume")
	assert.Less(t, cli.turns(t), len(titles), "the docs after the stop are never sent")

	t.Run("and resumes once turns complete again", func(t *testing.T) {
		cli.clear(t, "limit")

		require.NoError(t, fx.judge(t, cli.args("--model", "gpt-5.6-luna", "--resume")...))

		jf := fx.annotations(t, "codex-cli")
		graded, unjudged := jf.GradeCounts()
		assert.Equal(t, len(titles), graded)
		assert.Zero(t, unjudged)
		assert.Len(t, jf.Meta.Sessions, 2)
	})
}

func TestShowJudgments_ListsTheSessions(t *testing.T) {
	jf := judgmentsWithGrades(2, 1, 0)
	jf.Meta.Sessions = []meta.Session{
		{
			StartedAt: time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC), EndedAt: time.Date(2026, 12, 6, 11, 30, 0, 0, time.UTC),
			CLIVersion: "codex-cli 0.146.0", Grades: 2,
		},
		{
			StartedAt: time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC), EndedAt: time.Date(2026, 12, 8, 14, 5, 0, 0, time.UTC),
			CLIVersion: "codex-cli 0.147.0", Grades: 1,
		},
	}
	var out bytes.Buffer

	showJudgments(&out, jf)

	for _, shown := range []string{"2026-12-06 09:00", "2026-12-06 11:30", "codex-cli 0.146.0", "2026-12-08 14:00", "codex-cli 0.147.0"} {
		assert.Contains(t, out.String(), shown)
	}

	t.Run("a file from before sessions were recorded shows none", func(t *testing.T) {
		var out bytes.Buffer

		showJudgments(&out, judgmentsWithGrades(2))

		assert.NotContains(t, out.String(), "Sessions")
	})
}
