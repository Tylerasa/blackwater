package spec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ClaudeCodeClient sends each prompt through the Claude Code CLI installed
// on this machine (`claude -p`), so generate runs on the Claude plan you
// are logged in with instead of an API key. The model still runs on
// Anthropic's servers: the sample body leaves the machine either way.
type ClaudeCodeClient struct {
	Binary  string        // path to the claude executable
	Model   string        // passed to --model; aliases and full model IDs both work
	Timeout time.Duration // per call; zero means no limit beyond ctx
}

// NewClaudeCodeClient finds `claude` on PATH and reads LEDGER_MODEL the
// same way NewAnthropicClient does.
func NewClaudeCodeClient() (*ClaudeCodeClient, error) {
	bin, err := exec.LookPath("claude")
	if err != nil {
		return nil, errors.New("spec: claude not found on PATH; install Claude Code or set LEDGER_LLM=api")
	}
	model := os.Getenv("LEDGER_MODEL")
	if model == "" {
		model = DefaultModel
	}
	return &ClaudeCodeClient{Binary: bin, Model: model, Timeout: 3 * time.Minute}, nil
}

// claudeCodeResult is the part of `claude -p --output-format json` output
// we need. A failed call still prints this object, with IsError set and
// the reason in Result.
type claudeCodeResult struct {
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
}

// Complete runs one non-interactive Claude Code turn. The flags reduce it
// to a plain completion: no tools (it cannot read or edit files), no MCP
// servers, no user or project settings or hooks, no saved session. The
// user message goes in on stdin so SMS text never shows up in `ps`.
func (c *ClaudeCodeClient) Complete(ctx context.Context, systemPrompt, userMessage string) (string, error) {
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	args := []string{
		"-p",
		"--output-format", "json",
		"--system-prompt", systemPrompt,
		"--tools", "",
		"--strict-mcp-config",
		"--restricted",
		"--no-session-persistence",
	}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	cmd := exec.CommandContext(ctx, c.Binary, args...)
	cmd.Stdin = strings.NewReader(userMessage)
	// Outside the repo, so Claude Code doesn't load this project's
	// context or memory into the conversation.
	cmd.Dir = os.TempDir()
	// ledger loads .env into its own environment. An inherited
	// ANTHROPIC_API_KEY would make Claude Code bill that key instead of
	// the logged-in plan. Thinking is off, as on the API path: Claude Code
	// otherwise turns it on, which made each spec ~7x slower (12s vs 1.7s)
	// for no gain the validation loop doesn't already give.
	cmd.Env = append(withoutEnv(os.Environ(), "ANTHROPIC_API_KEY"), "MAX_THINKING_TOKENS=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	var res claudeCodeResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		if runErr != nil {
			return "", fmt.Errorf("spec: claude: %w: %s", runErr, truncate(strings.TrimSpace(stderr.String()), 200))
		}
		return "", fmt.Errorf("spec: claude: decode output: %w: %s", err, truncate(stdout.String(), 200))
	}
	if res.IsError {
		return "", fmt.Errorf("spec: claude: %s", res.Result)
	}
	if runErr != nil {
		return "", fmt.Errorf("spec: claude: %w", runErr)
	}
	return res.Result, nil
}

func withoutEnv(env []string, key string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return out
}
