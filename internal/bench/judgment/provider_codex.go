package judgment

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tadjov/sengi/internal/bench/meta"
)

const (
	codexDefaultBinary = "codex"
	// codexChatGPTLogin is what `codex login status` prints for a ChatGPT login.
	codexChatGPTLogin = "Logged in using ChatGPT"
	// codexFailedTurnLimit is how many turns may fail in a row before the run
	// stops: codex exec's stream gives a usage limit no type or code to tell
	// it from any other failure.
	codexFailedTurnLimit = 5

	servingModelUnverified = "unverified"
)

// codexModelID is a model slug as the Codex catalog spells it.
var codexModelID = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)

// The three lists below keep the operator's config, rules, project docs,
// skills and every tool feature out of a grading call. The model's catalog
// entry still gives it the code-mode exec and wait tools, which no switch
// removes.
var codexIsolationFlags = []string{
	"--ignore-user-config",
	"--ignore-rules",
	"--ephemeral",
	"--skip-git-repo-check",
	"-s", "read-only",
}

var codexIsolationConfig = []string{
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
}

var codexDisabledFeatures = []string{
	"shell_tool", "unified_exec", "apps", "browser_use", "computer_use", "image_generation", "multi_agent",
	"plugins", "skill_search", "tool_suggest", "goals", "hooks", "code_mode_host", "code_mode", "in_app_browser",
	"personality", "remote_plugin", "workspace_dependencies", "shell_snapshot",
}

// codexAPIKeys are variables codex exec authenticates with ahead of the
// stored login, which would bill API credit instead of the ChatGPT plan.
var codexAPIKeys = []string{"CODEX_API_KEY", "OPENAI_API_KEY"}

// codexCLIProvider drives `codex exec` as a subprocess. It sends no output
// budget: codex exec has no setting for one.
type codexCLIProvider struct {
	binary  string
	version string
	model   string
	effort  Effort

	mu          sync.Mutex
	failedTurns int
}

func newCodexCLIProvider(opts StrategyOptions) (LLMProvider, error) {
	if err := requireCodexModel(opts.Model); err != nil {
		return nil, err
	}
	if err := requireEffort(ProviderCodexCLI, opts.Effort); err != nil {
		return nil, err
	}
	name := opts.CLIBinary
	if name == "" {
		name = codexDefaultBinary
	}
	bin, err := resolveCLIBinary(name)
	if err != nil {
		return nil, err
	}
	version, err := cliVersion(bin)
	if err != nil {
		return nil, err
	}
	p := &codexCLIProvider{binary: bin, version: version, model: opts.Model, effort: opts.Effort}
	if err := p.requireChatGPTLogin(); err != nil {
		return nil, err
	}
	if err := p.requireCatalogued(); err != nil {
		return nil, err
	}
	return p, nil
}

func requireCodexModel(model string) error {
	if model == "" {
		return fmt.Errorf("provider %s needs --model to name a Codex model id, e.g. --model gpt-5.6-luna", ProviderCodexCLI)
	}
	if !codexModelID.MatchString(model) || strings.HasPrefix(model, "claude-") || slices.Contains(ClaudeModelAliases(), model) {
		return fmt.Errorf("provider %s: --model %q is not a lowercase Codex model id such as gpt-5.6-luna", ProviderCodexCLI, model)
	}
	return nil
}

// requireChatGPTLogin keeps the CLI's own words out of the error: for an API
// key login they hold part of the key.
func (p *codexCLIProvider) requireChatGPTLogin() error {
	out, _ := p.query("login", "status")
	if !bytes.Contains(out, []byte(codexChatGPTLogin)) {
		return fmt.Errorf("provider %s grades on a ChatGPT login, and `%s login status` reports none: run `codex login`",
			ProviderCodexCLI, codexDefaultBinary)
	}
	return nil
}

// requireCatalogued refuses a model the CLI does not list and an effort the
// model does not take, which codex exec would only fail on per grade.
func (p *codexCLIProvider) requireCatalogued() error {
	out, err := p.query("debug", "models")
	if err != nil {
		return fmt.Errorf("read the model catalog of %s: %w", p.binary, err)
	}
	var catalog codexModelCatalog
	if err := json.Unmarshal(out, &catalog); err != nil {
		return fmt.Errorf("parse the model catalog of %s: %w", p.binary, err)
	}
	for _, model := range catalog.Models {
		if model.Slug != p.model {
			continue
		}
		levels := make([]string, len(model.SupportedReasoningLevels))
		for i, level := range model.SupportedReasoningLevels {
			levels[i] = level.Effort
		}
		if !slices.Contains(levels, string(p.effort)) {
			return fmt.Errorf("provider %s: --effort %s is not a level %s takes (%s)",
				ProviderCodexCLI, p.effort, p.model, strings.Join(levels, ", "))
		}
		return nil
	}
	return fmt.Errorf("provider %s: --model %q is not in the catalog `%s debug models` lists", ProviderCodexCLI, p.model, codexDefaultBinary)
}

// query runs a codex subcommand that only reports, and returns everything it printed.
func (p *codexCLIProvider) query(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.binary, args...)
	cmd.Env = codexCLIEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	return append(out, stderr.Bytes()...), err
}

type codexModelCatalog struct {
	Models []struct {
		Slug                     string `json:"slug"`
		SupportedReasoningLevels []struct {
			Effort string `json:"effort"`
		} `json:"supported_reasoning_levels"`
	} `json:"models"`
}

func (p *codexCLIProvider) Name() Provider     { return ProviderCodexCLI }
func (p *codexCLIProvider) Model() string      { return p.model }
func (p *codexCLIProvider) Effort() Effort     { return p.effort }
func (p *codexCLIProvider) CLIVersion() string { return p.version }

func (p *codexCLIProvider) Invocation() string {
	return codexDefaultBinary + " --version " + p.version + "; " +
		codexDefaultBinary + " " + strings.Join(p.args("<instructions-file>"), " ")
}

func (p *codexCLIProvider) annotateJudge(judge *meta.Judge) {
	judge.MaxOutputTokens = 0
	judge.ServingModel = servingModelUnverified
}

func (p *codexCLIProvider) args(instructionsFile string) []string {
	args := append([]string{"exec", "--json"}, codexIsolationFlags...)
	args = append(args, "--model", p.model,
		"-c", "model_reasoning_effort="+strconv.Quote(string(p.effort)),
		"-c", "model_instructions_file="+strconv.Quote(instructionsFile))
	for _, setting := range codexIsolationConfig {
		args = append(args, "-c", setting)
	}
	for _, feature := range codexDisabledFeatures {
		args = append(args, "--disable", feature)
	}
	return append(args, "-")
}

// Complete runs the CLI from an empty directory of its own, the rubric in a
// file beside it and the request on stdin. After codexFailedTurnLimit failed
// turns in a row it returns a RunStopError.
func (p *codexCLIProvider) Complete(ctx context.Context, req CompletionRequest) (string, error) {
	files, err := newCodexRequestFiles(requestDir(p.model, p.effort, req), req.System)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(files.root)

	cmd := exec.CommandContext(ctx, p.binary, p.args(files.instructions)...)
	cmd.Dir = files.workDir
	cmd.Env = codexCLIEnv()
	cmd.Stdin = strings.NewReader(req.User)
	out, runErr := cmd.Output()
	if err := ctx.Err(); err != nil {
		return "", err
	}

	turn, err := readCodexTurn(out)
	if err != nil {
		return "", p.failedTurn(fmt.Errorf("read the event stream of %s: %w", p.binary, err))
	}
	if failure := turn.failure(runErr); failure != nil {
		return "", p.failedTurn(fmt.Errorf("%s: %w", p.binary, failure))
	}
	p.completedTurn()
	if len(turn.notices) > 0 {
		return "", fmt.Errorf("%s reported: %s", p.binary, strings.Join(turn.notices, "; "))
	}
	if len(turn.toolCalls) > 0 {
		return "", &ToolUseError{Tools: turn.toolCalls}
	}
	if turn.reply == "" {
		return "", fmt.Errorf("%s completed its turn without a reply", p.binary)
	}
	return turn.reply, nil
}

func (p *codexCLIProvider) failedTurn(err error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.failedTurns++
	if p.failedTurns < codexFailedTurnLimit {
		return err
	}
	return &RunStopError{
		Reason: fmt.Sprintf("%d %s turns failed in a row, which is how a plan's usage limit shows: "+
			"rerun with --resume once it resets", p.failedTurns, ProviderCodexCLI),
		Err: err,
	}
}

func (p *codexCLIProvider) completedTurn() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.failedTurns = 0
}

func codexCLIEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(codexAPIKeys, name)
	})
}

type codexRequestFiles struct {
	root         string
	workDir      string
	instructions string
}

// newCodexRequestFiles keeps the instructions file out of the directory the
// CLI works in, which stays empty.
func newCodexRequestFiles(root, instructions string) (codexRequestFiles, error) {
	files := codexRequestFiles{
		root:         root,
		workDir:      filepath.Join(root, "work"),
		instructions: filepath.Join(root, "instructions.md"),
	}
	if err := os.RemoveAll(root); err != nil {
		return codexRequestFiles{}, fmt.Errorf("clear the judge's working directory: %w", err)
	}
	if err := os.MkdirAll(files.workDir, 0o700); err != nil {
		return codexRequestFiles{}, fmt.Errorf("create the judge's working directory: %w", err)
	}
	if err := os.WriteFile(files.instructions, []byte(instructions), 0o600); err != nil {
		return codexRequestFiles{}, fmt.Errorf("write the judge's instructions file: %w", err)
	}
	return files, nil
}

// codexTurn is what one `codex exec --json` stream says about its turn.
type codexTurn struct {
	completed bool
	// reply is the last agent message.
	reply string
	// errors are what error and turn.failed events reported.
	errors []string
	// notices are error items, which a completed turn can carry: a warning,
	// or that another model answered.
	notices   []string
	toolCalls []string
}

// codexEvent is one line of the stream. An error carries only its message.
type codexEvent struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error"`
	Item *struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Message string `json:"message"`
	} `json:"item"`
}

func readCodexTurn(stream []byte) (codexTurn, error) {
	var turn codexTurn
	lines := bufio.NewScanner(bytes.NewReader(stream))
	lines.Buffer(nil, len(stream)+1)
	for lines.Scan() {
		line := bytes.TrimSpace(lines.Bytes())
		if len(line) == 0 {
			continue
		}
		var event codexEvent
		if err := json.Unmarshal(line, &event); err != nil {
			return codexTurn{}, fmt.Errorf("%w (line: %q)", err, line)
		}
		turn.record(event)
	}
	return turn, lines.Err()
}

func (t *codexTurn) record(event codexEvent) {
	switch event.Type {
	case "turn.completed":
		t.completed = true
	case "error":
		t.errors = append(t.errors, event.Message)
	case "turn.failed":
		message := "turn failed"
		if event.Error != nil {
			message = event.Error.Message
		}
		t.errors = append(t.errors, message)
	case "item.started", "item.updated", "item.completed":
		if event.Item != nil {
			t.recordItem(event.Type, event.Item.Type, event.Item.Text, event.Item.Message)
		}
	}
}

// recordItem takes every item that is not a message, reasoning or an error
// for a tool call, so a tool a later CLI adds is not graded past.
func (t *codexTurn) recordItem(eventType, itemType, text, message string) {
	switch itemType {
	case "agent_message":
		if eventType == "item.completed" {
			t.reply = text
		}
	case "reasoning":
	case "error":
		if eventType == "item.completed" {
			t.notices = append(t.notices, message)
		}
	default:
		if !slices.Contains(t.toolCalls, itemType) {
			t.toolCalls = append(t.toolCalls, itemType)
		}
	}
}

// failure is why the turn did not complete, nil when it did.
func (t codexTurn) failure(runErr error) error {
	if len(t.errors) > 0 {
		return errors.New(strings.Join(slices.Compact(t.errors), "; "))
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return fmt.Errorf("exit %d: %s", exitErr.ExitCode(), bytes.TrimSpace(exitErr.Stderr))
	}
	if runErr != nil {
		return runErr
	}
	if !t.completed {
		return errors.New("the stream ended before the turn completed")
	}
	return nil
}
