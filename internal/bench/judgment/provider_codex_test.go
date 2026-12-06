package judgment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func skipWithoutShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake binary is a POSIX shell script")
	}
}

func codexStrategy(t *testing.T, cli *fakeCodexCLI) *LLMStrategy {
	t.Helper()
	s, err := NewLLMStrategy(StrategyOptions{Provider: ProviderCodexCLI, CLIBinary: cli.path, Model: "gpt-5.6-luna", Effort: EffortLow})
	require.NoError(t, err)
	return s
}

func gradeJSON(doc GradingDoc, grade int) string {
	return `{"doc_id":"` + doc.ID.String() + `","grade":` + strconv.Itoa(grade) + `}`
}

// The codex CLI grades from an empty directory of its own, on the rubric in
// an instructions file and the request on stdin, with the operator's config,
// rules, project docs, skills and tool features off.
func TestCodexCLIProvider_GradesIsolatedAndRecordsItsInvocation(t *testing.T) {
	skipWithoutShell(t)
	doc := GradingDoc{ID: uuid.New(), Title: "Climate summit opens in Belem"}
	cli := newFakeCodexCLI(t)
	cli.answer(t, gradeJSON(doc, 2))
	s := codexStrategy(t, cli)

	grade, err := s.Grade(context.Background(), GradingQuery{ID: "q1", Text: "climate change"}, doc)

	require.NoError(t, err)
	assert.Equal(t, 2, grade)
	call := cli.call(t)
	assert.Equal(t, []string{"exec", "--json"}, call.args[:2])
	assert.Equal(t, "-", call.args[len(call.args)-1], "the request is read from stdin")
	assert.Equal(t, "gpt-5.6-luna", call.flag(t, "--model"))
	assert.Equal(t, "read-only", call.flag(t, "-s"))
	for _, isolating := range []string{"--ignore-user-config", "--ignore-rules", "--ephemeral", "--skip-git-repo-check"} {
		assert.Contains(t, call.args, isolating)
	}
	config := call.values("-c")
	for _, setting := range []string{
		`model_reasoning_effort="low"`,
		"include_permissions_instructions=false",
		"include_apps_instructions=false",
		"include_collaboration_mode_instructions=false",
		"include_environment_context=false",
		"project_doc_max_bytes=0",
		"agents.enabled=false",
		`web_search="disabled"`,
		"skills.include_instructions=false",
		"skills.bundled.enabled=false",
		"cloud.skills.enabled=false",
		"tools.experimental_request_user_input.enabled=false",
		"tools.update_plan.enabled=false",
	} {
		assert.Contains(t, config, setting)
	}
	assert.ElementsMatch(t, []string{
		"shell_tool", "unified_exec", "apps", "browser_use", "computer_use", "image_generation", "multi_agent",
		"plugins", "skill_search", "tool_suggest", "goals", "hooks", "code_mode_host", "code_mode", "in_app_browser",
		"personality", "remote_plugin", "workspace_dependencies", "shell_snapshot",
	}, call.values("--disable"))

	assert.Equal(t, systemPrompt, call.instructions, "the rubric is the model's instructions file")
	assert.Contains(t, call.stdin, "Climate summit opens in Belem")
	assert.NotContains(t, call.stdin, systemPrompt, "the rubric goes through its file, not into the request")

	workDir, err := os.Getwd()
	require.NoError(t, err)
	assert.NotEqual(t, workDir, call.cwd)
	assert.Empty(t, call.cwdListing, "nothing in the working directory for the CLI to discover")
	assert.NoDirExists(t, call.cwd, "the working directory is removed after the call")
	assert.NoFileExists(t, call.instructionsPath, "the instructions file is removed after the call")

	judge := s.Describe()
	assert.Equal(t, "codex-cli", judge.Provider)
	assert.Equal(t, "gpt-5.6-luna", judge.Model)
	assert.Equal(t, "low", judge.Effort)
	assert.Contains(t, judge.Invocation, "--ignore-user-config")
	assert.Contains(t, judge.Invocation, "--disable code_mode")
	assert.NotContains(t, judge.Invocation, systemPrompt, "the judge block names the prompt by version, not by text")
	assert.NotContains(t, judge.Invocation, call.instructionsPath, "a temporary path would make every run another judge")
}

// codex exec's stream names no model and takes no output cap, so the judge
// block claims neither.
func TestCodexCLIProvider_JudgeBlockSaysWhatItCannotVerify(t *testing.T) {
	skipWithoutShell(t)

	judge := codexStrategy(t, newFakeCodexCLI(t)).Describe()

	assert.Equal(t, "unverified", judge.ServingModel)
	assert.Zero(t, judge.MaxOutputTokens)
}

func TestCodexCLIProvider_RecordsTheCLIVersionNotItsPath(t *testing.T) {
	skipWithoutShell(t)
	describe := func(version string) string {
		t.Helper()
		cli := newFakeCodexCLI(t)
		cli.version = version
		cli.write(t)
		return codexStrategy(t, cli).Describe().Invocation
	}

	installed := describe("codex-cli 0.146.0")

	assert.Equal(t, installed, describe("codex-cli 0.146.0"), "same version under another path")
	assert.NotEqual(t, installed, describe("codex-cli 0.147.0"), "an upgraded CLI")
	assert.Contains(t, installed, "codex-cli 0.146.0")
}

// The CLI that answered --version grades the whole run, whatever an update
// re-points the codex link at.
func TestCodexCLIProvider_GradesOnTheBinaryItRecordedTheVersionOf(t *testing.T) {
	skipWithoutShell(t)
	doc := GradingDoc{ID: uuid.New(), Title: "Floods reach Belgrade"}
	installed, updated := newFakeCodexCLI(t), newFakeCodexCLI(t)
	installed.answer(t, gradeJSON(doc, 2))
	updated.version = "codex-cli 0.147.0"
	updated.answer(t, gradeJSON(doc, 2))
	link := filepath.Join(t.TempDir(), "codex")
	require.NoError(t, os.Symlink(installed.path, link))
	s, err := NewLLMStrategy(StrategyOptions{Provider: ProviderCodexCLI, CLIBinary: link, Model: "gpt-5.6-luna", Effort: EffortLow})
	require.NoError(t, err)

	require.NoError(t, os.Remove(link))
	require.NoError(t, os.Symlink(updated.path, link))
	_, err = s.Grade(context.Background(), GradingQuery{ID: "q1", Text: "floods"}, doc)

	require.NoError(t, err)
	assert.True(t, installed.graded(), "the recorded CLI grades")
	assert.False(t, updated.graded(), "the CLI the link now points at never grades")
	assert.Contains(t, s.Describe().Invocation, "codex-cli 0.146.0")
}

func TestCodexCLIProvider_GradesFromTheLastAgentMessage(t *testing.T) {
	skipWithoutShell(t)
	doc := GradingDoc{ID: uuid.New(), Title: "Floods reach Belgrade"}
	cli := newFakeCodexCLI(t)
	cli.stream(t, 0,
		`{"type":"thread.started","thread_id":"t1"}`,
		`{"type":"turn.started"}`,
		codexItem("reasoning", "text", "weighing the article"),
		codexItem("agent_message", "text", gradeJSON(doc, 0)),
		codexItem("agent_message", "text", gradeJSON(doc, 3)),
		codexTurnCompleted,
	)

	grade, err := codexStrategy(t, cli).Grade(context.Background(), GradingQuery{ID: "q1", Text: "floods"}, doc)

	require.NoError(t, err)
	assert.Equal(t, 3, grade)
}

// A turn that fails, errors or ends without a reply has no grade to give.
func TestCodexCLIProvider_LeavesADocWithoutACleanReplyUnjudged(t *testing.T) {
	skipWithoutShell(t)
	doc := GradingDoc{ID: uuid.New(), Title: "Floods reach Belgrade"}
	reply := codexItem("agent_message", "text", gradeJSON(doc, 2))
	tests := []struct {
		name     string
		exitCode int
		events   []string
		message  string
	}{
		{
			name: "an error event", exitCode: 1, message: "stream disconnected",
			events: []string{`{"type":"turn.started"}`, reply, `{"type":"error","message":"stream disconnected"}`, codexTurnCompleted},
		},
		{
			name: "a failed turn", exitCode: 1, message: "the server is overloaded",
			events: []string{`{"type":"turn.started"}`, reply, `{"type":"turn.failed","error":{"message":"the server is overloaded"}}`},
		},
		{
			name: "a notice that another model answered", message: "model rerouted",
			events: []string{`{"type":"turn.started"}`, codexItem("error", "message", "model rerouted: gpt-5.6-luna -> gpt-5.6-terra"), reply, codexTurnCompleted},
		},
		{name: "no reply", events: []string{`{"type":"turn.started"}`, codexTurnCompleted}},
		{name: "an empty reply", events: []string{`{"type":"turn.started"}`, codexItem("agent_message", "text", ""), codexTurnCompleted}},
		{name: "a turn that never completed", events: []string{`{"type":"turn.started"}`, reply}},
		{name: "a CLI that exits non-zero", exitCode: 2, events: []string{`{"type":"turn.started"}`, reply, codexTurnCompleted}},
		{name: "output that is not the event stream", events: []string{"Reading prompt from stdin..."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cli := newFakeCodexCLI(t)
			cli.stream(t, tt.exitCode, tt.events...)

			grade, err := codexStrategy(t, cli).Grade(context.Background(), GradingQuery{ID: "q1", Text: "floods"}, doc)

			require.Error(t, err)
			assert.Equal(t, GradeUnjudged, grade)
			assert.Contains(t, err.Error(), tt.message)
			var stop *RunStopError
			assert.False(t, errors.As(err, &stop), "one bad turn does not stop the run")
		})
	}
}

// Claude grades with no tools; a Codex turn that used one is not the same judge.
func TestCodexCLIProvider_LeavesADocGradedAfterAToolCallUnjudged(t *testing.T) {
	skipWithoutShell(t)
	doc := GradingDoc{ID: uuid.New(), Title: "Floods reach Belgrade"}
	tests := []struct {
		name string
		tool string
	}{
		{name: "a command", tool: `{"type":"item.completed","item":{"id":"item_0","type":"command_execution","command":"ls","aggregated_output":"","exit_code":0,"status":"completed"}}`},
		{name: "a command that only started", tool: `{"type":"item.started","item":{"id":"item_0","type":"command_execution","command":"ls","aggregated_output":"","status":"in_progress"}}`},
		{name: "an MCP tool", tool: `{"type":"item.completed","item":{"id":"item_0","type":"mcp_tool_call","server":"s","tool":"t","status":"completed"}}`},
		{name: "a web search", tool: `{"type":"item.completed","item":{"id":"item_0","type":"web_search","query":"floods"}}`},
		{name: "an item type this CLI version does not know", tool: `{"type":"item.completed","item":{"id":"item_0","type":"code_mode_call"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cli := newFakeCodexCLI(t)
			cli.stream(t, 0, `{"type":"turn.started"}`, tt.tool, codexItem("agent_message", "text", gradeJSON(doc, 2)), codexTurnCompleted)

			grade, err := codexStrategy(t, cli).Grade(context.Background(), GradingQuery{ID: "q1", Text: "floods"}, doc)

			var toolUse *ToolUseError
			require.ErrorAs(t, err, &toolUse)
			assert.Equal(t, GradeUnjudged, grade)
		})
	}
}

// codex exec's stream gives a usage limit no type or code, so turns failing
// one after another are what stops the run.
func TestCodexCLIProvider_StopsTheRunWhenTurnsKeepFailing(t *testing.T) {
	skipWithoutShell(t)
	doc := GradingDoc{ID: uuid.New(), Title: "Floods reach Belgrade"}
	cli := newFakeCodexCLI(t)
	cli.stream(t, 1, `{"type":"turn.started"}`, `{"type":"turn.failed","error":{"message":"You've hit your usage limit."}}`)
	s := codexStrategy(t, cli)
	gradeUntilStopped := func() (*RunStopError, int) {
		t.Helper()
		for turn := 1; turn <= 50; turn++ {
			_, err := s.Grade(context.Background(), GradingQuery{ID: "q1", Text: "floods"}, doc)
			require.Error(t, err)
			var stop *RunStopError
			if errors.As(err, &stop) {
				return stop, turn
			}
		}
		t.Fatal("50 failed turns in a row did not stop the run")
		return nil, 0
	}

	stop, turns := gradeUntilStopped()

	assert.Greater(t, turns, 1, "one failed turn is not a usage limit")
	assert.Contains(t, stop.Error(), "--resume")
	assert.Contains(t, stop.Error(), "You've hit your usage limit.")

	t.Run("a completed turn starts the count again", func(t *testing.T) {
		cli.answer(t, gradeJSON(doc, 2))
		_, err := s.Grade(context.Background(), GradingQuery{ID: "q1", Text: "floods"}, doc)
		require.NoError(t, err)
		cli.stream(t, 1, `{"type":"turn.started"}`, `{"type":"turn.failed","error":{"message":"You've hit your usage limit."}}`)

		_, again := gradeUntilStopped()

		assert.Equal(t, turns, again)
	})
}

// An API key in the environment would grade on API credit, past the ChatGPT
// login the provider checked.
func TestCodexCLIProvider_KeepsAPIKeysFromTheCLI(t *testing.T) {
	skipWithoutShell(t)
	t.Setenv("CODEX_API_KEY", "sk-test-codex")
	t.Setenv("OPENAI_API_KEY", "sk-test-openai")
	t.Setenv("CODEX_HOME", "/somewhere/else")
	doc := GradingDoc{ID: uuid.New(), Title: "Floods reach Belgrade"}
	cli := newFakeCodexCLI(t)
	cli.answer(t, gradeJSON(doc, 2))

	_, err := codexStrategy(t, cli).Grade(context.Background(), GradingQuery{ID: "q1", Text: "floods"}, doc)

	require.NoError(t, err)
	env := cli.call(t).env
	assert.NotContains(t, env, "CODEX_API_KEY")
	assert.NotContains(t, env, "OPENAI_API_KEY")
	assert.Equal(t, "/somewhere/else", env["CODEX_HOME"], "the login is read from the operator's CODEX_HOME")
}

func TestCodexCLIProvider_RefusesToStart(t *testing.T) {
	skipWithoutShell(t)
	tests := []struct {
		name    string
		prepare func(*fakeCodexCLI)
		model   string
		effort  Effort
		message string
	}{
		{name: "a claude model", model: "claude-sonnet-5-5", effort: EffortLow, message: "--model"},
		{name: "a claude alias", model: "sonnet", effort: EffortLow, message: "--model"},
		{name: "no model", model: "", effort: EffortLow, message: "--model"},
		{name: "a model id that is not a lowercase slug", model: "GPT-5.6-Luna", effort: EffortLow, message: "--model"},
		{name: "a model the CLI does not list", model: "gpt-9-nova", effort: EffortLow, message: "gpt-9-nova"},
		{name: "no effort", model: "gpt-5.6-luna", effort: "", message: "--effort"},
		{name: "an effort the model does not take", model: "gpt-5.6-luna", effort: EffortMax, message: "--effort"},
		{
			name: "an API key login", model: "gpt-5.6-luna", effort: EffortLow, message: "ChatGPT",
			prepare: func(c *fakeCodexCLI) { c.login = "Logged in using an API key - sk-proj-***ABCDE" },
		},
		{
			name: "no login", model: "gpt-5.6-luna", effort: EffortLow, message: "ChatGPT",
			prepare: func(c *fakeCodexCLI) { c.login, c.loginExit = "Not logged in", 1 },
		},
		{
			name: "a CLI that does not report its version", model: "gpt-5.6-luna", effort: EffortLow, message: "--version",
			prepare: func(c *fakeCodexCLI) { c.versionExit = 1 },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cli := newFakeCodexCLI(t)
			if tt.prepare != nil {
				tt.prepare(cli)
				cli.write(t)
			}

			_, err := NewLLMStrategy(StrategyOptions{Provider: ProviderCodexCLI, CLIBinary: cli.path, Model: tt.model, Effort: tt.effort})

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.message)
			assert.NotContains(t, err.Error(), "ABCDE", "what the CLI prints about a key stays out of the error")
			assert.False(t, cli.graded())
		})
	}
}

func TestCodexCLIProvider_FailsWithoutACLI(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-codex-here")

	_, err := NewLLMStrategy(StrategyOptions{Provider: ProviderCodexCLI, CLIBinary: missing, Model: "gpt-5.6-luna", Effort: EffortLow})

	require.Error(t, err)
	assert.Contains(t, err.Error(), missing)
}

const codexTurnCompleted = `{"type":"turn.completed","usage":{"input_tokens":1522,"cached_input_tokens":0,"output_tokens":9}}`

// codexItem is an item.completed event whose item holds value under key.
func codexItem(itemType, key, value string) string {
	event, err := json.Marshal(map[string]any{
		"type": "item.completed",
		"item": map[string]any{"id": "item_0", "type": itemType, key: value},
	})
	if err != nil {
		panic(err)
	}
	return string(event)
}

// fakeCodexCLI stands in for the codex binary: it answers --version, login
// status and debug models, records the exec call it gets and prints a stream.
type fakeCodexCLI struct {
	path        string
	recordDir   string
	version     string
	versionExit int
	login       string
	loginExit   int
	// efforts are the levels the catalog lists for gpt-5.6-luna.
	efforts  []string
	events   []string
	exitCode int
}

func newFakeCodexCLI(t *testing.T) *fakeCodexCLI {
	t.Helper()
	cli := &fakeCodexCLI{
		path:      filepath.Join(t.TempDir(), "codex"),
		recordDir: t.TempDir(),
		version:   "codex-cli 0.146.0",
		login:     "Logged in using ChatGPT",
		efforts:   []string{"low", "medium", "high", "xhigh"},
	}
	cli.write(t)
	return cli
}

// answer makes the CLI complete a turn whose only message is reply.
func (c *fakeCodexCLI) answer(t *testing.T, reply string) {
	t.Helper()
	c.stream(t, 0, `{"type":"thread.started","thread_id":"t1"}`, `{"type":"turn.started"}`,
		codexItem("agent_message", "text", reply), codexTurnCompleted)
}

func (c *fakeCodexCLI) stream(t *testing.T, exitCode int, events ...string) {
	t.Helper()
	c.events, c.exitCode = events, exitCode
	c.write(t)
}

func (c *fakeCodexCLI) write(t *testing.T) {
	t.Helper()
	levels := make([]map[string]string, len(c.efforts))
	for i, effort := range c.efforts {
		levels[i] = map[string]string{"effort": effort}
	}
	catalog, err := json.Marshal(map[string]any{"models": []map[string]any{
		{"slug": "gpt-5.6-terra", "supported_reasoning_levels": []map[string]string{{"effort": "max"}}},
		{"slug": "gpt-5.6-luna", "supported_reasoning_levels": levels},
	}})
	require.NoError(t, err)
	record := func(name string) string { return filepath.Join(c.recordDir, name) }
	script := `#!/bin/sh
case "$1" in
--version)
  echo "` + c.version + `"
  exit ` + strconv.Itoa(c.versionExit) + `
  ;;
login)
  echo "` + c.login + `" >&2
  exit ` + strconv.Itoa(c.loginExit) + `
  ;;
debug)
  cat <<'JSON'
` + string(catalog) + `
JSON
  exit 0
  ;;
esac
printf '%s\0' "$@" > "` + record("args") + `"
pwd -P > "` + record("cwd") + `"
ls -A > "` + record("listing") + `"
env > "` + record("env") + `"
for arg in "$@"; do
  case "$arg" in
  model_instructions_file=*)
    file=${arg#model_instructions_file=\"}
    file=${file%\"}
    printf '%s' "$file" > "` + record("instructions-path") + `"
    cp "$file" "` + record("instructions") + `"
    ;;
  esac
done
cat > "` + record("stdin") + `"
cat <<'JSONL'
` + strings.Join(c.events, "\n") + `
JSONL
exit ` + strconv.Itoa(c.exitCode) + `
`
	require.NoError(t, os.WriteFile(c.path, []byte(script), 0o755))
}

type fakeCodexCall struct {
	args             []string
	cwd              string
	cwdListing       string
	env              map[string]string
	stdin            string
	instructions     string
	instructionsPath string
}

// graded reports whether the CLI was run to grade, not only asked about itself.
func (c *fakeCodexCLI) graded() bool {
	_, err := os.Stat(filepath.Join(c.recordDir, "args"))
	return err == nil
}

func (c *fakeCodexCLI) call(t *testing.T) fakeCodexCall {
	t.Helper()
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(c.recordDir, name))
		require.NoError(t, err)
		return string(b)
	}
	call := fakeCodexCall{
		cwd:              strings.TrimSpace(read("cwd")),
		cwdListing:       read("listing"),
		stdin:            read("stdin"),
		instructions:     read("instructions"),
		instructionsPath: read("instructions-path"),
		env:              map[string]string{},
	}
	for _, arg := range bytes.Split(bytes.TrimSuffix([]byte(read("args")), []byte{0}), []byte{0}) {
		call.args = append(call.args, string(arg))
	}
	for _, line := range strings.Split(read("env"), "\n") {
		if name, value, ok := strings.Cut(line, "="); ok {
			call.env[name] = value
		}
	}
	return call
}

func (c fakeCodexCall) flag(t *testing.T, name string) string {
	t.Helper()
	values := c.values(name)
	require.Len(t, values, 1, "flag %s in %q", name, c.args)
	return values[0]
}

// values returns the value after every occurrence of a repeatable flag.
func (c fakeCodexCall) values(name string) []string {
	var values []string
	for i, arg := range c.args {
		if arg == name && i+1 < len(c.args) {
			values = append(values, c.args[i+1])
		}
	}
	return values
}
