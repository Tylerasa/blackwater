package spec

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeClaude writes a stand-in `claude` script that records its args,
// stdin and whether ANTHROPIC_API_KEY reached it, then prints stdout and
// exits with the given code.
func fakeClaude(t *testing.T, stdout string, exitCode int) (bin, dir string) {
	t.Helper()
	dir = t.TempDir()
	bin = filepath.Join(dir, "claude")
	out := filepath.Join(dir, "stdout.txt")
	if err := os.WriteFile(out, []byte(stdout), 0o644); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
for a in "$@"; do printf '%s\0' "$a"; done > "` + dir + `/args"
cat > "` + dir + `/stdin"
printf '%s' "${ANTHROPIC_API_KEY-unset}" > "` + dir + `/apikey"
printf '%s' "${MAX_THINKING_TOKENS-unset}" > "` + dir + `/thinking"
echo "something went wrong" >&2
cat "` + out + `"
exit ` + string(rune('0'+exitCode)) + `
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, dir
}

func claudeJSON(t *testing.T, isError bool, result string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"type": "result", "is_error": isError, "result": result})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestClaudeCodeClientGeneratesSpec(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-should-not-leak")
	bin, dir := fakeClaude(t, claudeJSON(t, false, goodSpecJSON), 0)
	c := &ClaudeCodeClient{Binary: bin, Model: "haiku"}

	s, err := Generate(context.Background(), GenerateOptions{
		Fingerprint: "fp",
		Sample:      sampleBody,
		Sender:      "MobileMoney",
		Client:      c,
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.Direction != DirectionDebit {
		t.Errorf("direction: got %q, want debit", s.Direction)
	}

	raw, _ := os.ReadFile(filepath.Join(dir, "args"))
	args := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	for _, want := range [][]string{
		{"-p"},
		{"--output-format", "json"},
		{"--system-prompt", systemPrompt},
		{"--tools", ""},
		{"--model", "haiku"},
		{"--restricted"},
	} {
		i := slices.Index(args, want[0])
		if i < 0 || (len(want) == 2 && (i+1 >= len(args) || args[i+1] != want[1])) {
			t.Errorf("args missing %q: %q", want, args)
		}
	}
	for _, a := range args {
		if strings.Contains(a, sampleBody) {
			t.Error("SMS body must go on stdin, not the command line")
		}
	}
	stdin, _ := os.ReadFile(filepath.Join(dir, "stdin"))
	if !strings.Contains(string(stdin), sampleBody) {
		t.Errorf("stdin should carry the user message, got %q", stdin)
	}
	key, _ := os.ReadFile(filepath.Join(dir, "apikey"))
	if string(key) != "unset" {
		t.Errorf("ANTHROPIC_API_KEY reached claude (%q); it would bill the key instead of the plan", key)
	}
	if thinking, _ := os.ReadFile(filepath.Join(dir, "thinking")); string(thinking) != "0" {
		t.Errorf("thinking should be off (MAX_THINKING_TOKENS=0), got %q", thinking)
	}
}

func TestClaudeCodeClientReportsErrors(t *testing.T) {
	cases := []struct {
		name   string
		stdout string
		exit   int
		want   string
	}{
		{"error result", claudeJSON(t, true, "There's an issue with the selected model"), 1, "issue with the selected model"},
		{"no json", "", 1, "something went wrong"},
	}
	for _, c := range cases {
		bin, _ := fakeClaude(t, c.stdout, c.exit)
		_, err := (&ClaudeCodeClient{Binary: bin}).Complete(context.Background(), "sys", "user")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want error containing %q", c.name, err, c.want)
		}
	}
}
