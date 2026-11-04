package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// guideAgent is a coding agent's CLI that writes guides: given the digest
// and an empty directory to run in, it returns the guide's JSON. Each runs
// without tools, plugins or the user's rules, so that it reads the digest
// alone and changes nothing.
type guideAgent interface {
	Name() string
	write(ctx context.Context, dir, digest string) ([]byte, error)
}

// guideAgentKind is an agent ghui knows: its name in settings and on the
// command line, its executable, and how to drive it.
type guideAgentKind struct {
	id, name, bin string
	make          func(path string) guideAgent
}

var guideAgentKinds = []guideAgentKind{
	{"claude", "Claude", "claude", func(path string) guideAgent { return claudeAgent{path} }},
	{"codex", "Codex", "codex", func(path string) guideAgent { return codexAgent{path} }},
	{"pi", "Pi", "pi", func(path string) guideAgent { return piAgent{path} }},
}

// findGuideAgent is the agent id names, or the first installed when id is
// empty.
func findGuideAgent(id string) (guideAgent, error) {
	var names []string
	for _, k := range guideAgentKinds {
		names = append(names, k.name)
		if id != "" && id != k.id {
			continue
		}
		if path, ok := findExecutable(k.bin); ok {
			return k.make(path), nil
		}
		if id != "" {
			return nil, fmt.Errorf("The %s CLI (%s) was not found. Install it, or choose another agent in Settings.", k.name, k.bin)
		}
	}
	if id != "" {
		return nil, fmt.Errorf("Unknown agent %q: choose %s.", id, strings.Join(guideAgentIDs(), ", "))
	}
	return nil, errors.New("Guided review needs the " + strings.Join(names, ", ") + " CLI. Install one and sign in, then try again.")
}

func guideAgentIDs() []string {
	ids := make([]string, len(guideAgentKinds))
	for i, k := range guideAgentKinds {
		ids[i] = k.id
	}
	return ids
}

// findExecutable looks in PATH, then where installers put CLIs, since
// apps opened from Finder inherit a minimal PATH.
func findExecutable(bin string) (string, bool) {
	if path, err := exec.LookPath(bin); err == nil {
		return path, true
	}
	home, _ := os.UserHomeDir()
	dirs := []string{filepath.Join(home, ".local/bin"), filepath.Join(home, ".claude/local"), "/opt/homebrew/bin", "/usr/local/bin"}
	if nvm, _ := filepath.Glob(filepath.Join(home, ".nvm/versions/node/*/bin")); len(nvm) > 0 {
		dirs = append(dirs, nvm[len(nvm)-1])
	}
	for _, dir := range dirs {
		path := filepath.Join(dir, bin)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, true
		}
	}
	return "", false
}

// runAgent runs an agent's executable in dir with the digest on its
// input, its own directory first in PATH for the runtime it needs.
func runAgent(ctx context.Context, name, path, dir, input string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.Stdin = strings.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return nil, fmt.Errorf("%s could not write the guide: %s", name, ellipsize(either(msg != "", msg, err.Error()), 300))
	}
	return stdout.Bytes(), nil
}

// guideInstructions ask for the schema's JSON of agents that cannot be
// given the schema itself.
func guideInstructions() string {
	return "Answer with one JSON object, and nothing else, matching this JSON Schema:\n" + guideSchema
}

type claudeAgent struct{ path string }

func (claudeAgent) Name() string { return "Claude" }

func (a claudeAgent) write(ctx context.Context, dir, digest string) ([]byte, error) {
	out, err := runAgent(ctx, a.Name(), a.path, dir, digest, "-p", "--output-format", "json", "--json-schema", guideSchema,
		"--model", "sonnet", "--permission-mode", "dontAsk", "--no-session-persistence", "--tools", "",
		"--strict-mcp-config", "--disable-slash-commands", "--setting-sources", "", "--system-prompt", guideSystemPrompt)
	if err != nil {
		return nil, err
	}
	var r struct {
		IsError          bool            `json:"is_error"`
		Result           string          `json:"result"`
		StructuredOutput json.RawMessage `json:"structured_output"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, fmt.Errorf("Could not read Claude's answer: %v", err)
	}
	if r.IsError {
		return nil, fmt.Errorf("Claude could not write the guide: %s", ellipsize(r.Result, 300))
	}
	if len(r.StructuredOutput) > 0 && string(r.StructuredOutput) != "null" {
		return r.StructuredOutput, nil
	}
	return []byte(r.Result), nil
}

type codexAgent struct{ path string }

func (codexAgent) Name() string { return "Codex" }

func (a codexAgent) write(ctx context.Context, dir, digest string) ([]byte, error) {
	schema, out := filepath.Join(dir, "schema.json"), filepath.Join(dir, "guide.json")
	if err := os.WriteFile(schema, []byte(guideSchema), 0o600); err != nil {
		return nil, err
	}
	if _, err := runAgent(ctx, a.Name(), a.path, dir, guideSystemPrompt+"\n\n"+digest, "exec", "--sandbox", "read-only", "--ephemeral",
		"--skip-git-repo-check", "--cd", dir, "--output-schema", schema, "--output-last-message", out, "-"); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(out)
	if err != nil {
		return nil, fmt.Errorf("Codex wrote no guide: %v", err)
	}
	return data, nil
}

// piAgent is Pi's CLI, which takes no schema: it is asked for the JSON, and
// the object is taken out of what it prints.
type piAgent struct{ path string }

func (piAgent) Name() string { return "Pi" }

func (a piAgent) write(ctx context.Context, dir, digest string) ([]byte, error) {
	return runAgent(ctx, a.Name(), a.path, dir, digest+"\n\n"+guideInstructions(), "-p", "--no-tools", "--no-extensions", "--no-mcp",
		"--no-skills", "--no-prompt-templates", "--no-context-files", "--no-themes", "--no-session", "--no-approve",
		"--system-prompt", guideSystemPrompt)
}
