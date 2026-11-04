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
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

// A guide walks a pull request's changes in the order they make sense, as
// codiff's walkthroughs do: an agent groups the hunks into chapters of
// stops, each saying what its hunks do. The agent only sees a digest of
// the diff, naming each hunk h1, h2…, and returns the grouping and the
// words; the hunks it leaves out are the guide's other changes.

type guide struct {
	Title    string         `json:"title"`
	Summary  string         `json:"summary"`
	Chapters []guideChapter `json:"chapters"`
	// agent wrote it; others are the hunks no stop shows.
	agent  string
	others []hunkRef
}

type guideChapter struct {
	Title string      `json:"title"`
	Stops []guideStop `json:"stops"`
}

type guideStop struct {
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Importance string   `json:"importance"`
	Hunks      []string `json:"hunks"`
	refs       []hunkRef
}

// hunkRef is a hunk of the pull request: its file's name, and its index
// in the file's patch as GitHub sent it.
type hunkRef struct {
	file string
	hunk int
}

func (g *guide) stops() []*guideStop {
	var out []*guideStop
	for i := range g.Chapters {
		for j := range g.Chapters[i].Stops {
			out = append(out, &g.Chapters[i].Stops[j])
		}
	}
	return out
}

const guideSchema = `{"type":"object","additionalProperties":false,"required":["title","summary","chapters"],"properties":{
"title":{"type":"string"},
"summary":{"type":"string"},
"chapters":{"type":"array","maxItems":6,"items":{"type":"object","additionalProperties":false,"required":["title","stops"],"properties":{
  "title":{"type":"string"},
  "stops":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["title","summary","importance","hunks"],"properties":{
    "title":{"type":"string"},
    "summary":{"type":"string"},
    "importance":{"type":"string","enum":["critical","normal","context"]},
    "hunks":{"type":"array","minItems":1,"maxItems":14,"items":{"type":"string"}}}}}}}}}}`

const guideSystemPrompt = "You write guided reviews of GitHub pull requests for ghui, a desktop review app. " +
	"Return only the JSON the schema asks for. Do not run commands or read files: everything you need is in the message."

// guideDigest is what the agent reads of a pull request: its intent and
// its hunks, each under an alias, its patch cut to share a budget, and the
// aliases' hunks.
func guideDigest(issue Issue, repo Repository, patches []editor.FilePatch) (string, map[string]hunkRef) {
	refs := map[string]hunkRef{}
	type entry struct {
		alias string
		ref   hunkRef
		h     editor.PatchHunk
	}
	var hunks []entry
	var generatedFiles []string
	for _, p := range patches {
		f := newDiffFile(p)
		if f.generated || f.binary() {
			generatedFiles = append(generatedFiles, f.name)
			continue
		}
		for i, h := range p.Hunks {
			alias := "h" + strconv.Itoa(len(hunks)+1)
			ref := hunkRef{file: f.name, hunk: i}
			refs[alias] = ref
			hunks = append(hunks, entry{alias, ref, h})
		}
	}
	budget, perHunk := 60000, 8000
	if len(hunks) >= 100 {
		budget, perHunk = 35000, 700
	} else if len(hunks) >= 30 {
		perHunk = 2500
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Pull request #%d in %s: %s\n", issue.Number, repo, issue.Title)
	if issue.BaseRef != "" {
		fmt.Fprintf(&b, "Merging %s into %s.\n", issue.HeadRef, issue.BaseRef)
	}
	if body := strings.TrimSpace(issue.Body); body != "" {
		fmt.Fprintf(&b, "\nThe author's description, which says what they meant, not what the code does:\n%s\n", truncate(body, 4000))
	}
	b.WriteString("\n" + guideContract(len(hunks), len(patches)) + "\n")
	if len(generatedFiles) > 0 {
		fmt.Fprintf(&b, "\nGenerated or binary files, left out: %s\n", strings.Join(generatedFiles, ", "))
	}
	b.WriteString("\nThe hunks, by file:\n")
	file := ""
	for k, e := range hunks {
		if e.ref.file != file {
			file = e.ref.file
			fmt.Fprintf(&b, "\n## %s\n", file)
		}
		fmt.Fprintf(&b, "\n### %s @@ -%d,%d +%d,%d @@ %s\n", e.alias, e.h.OldStart, e.h.OldLines, e.h.NewStart, e.h.NewLines, e.h.Section)
		share := min(perHunk, budget/max(len(hunks)-k, 1))
		text := truncate(strings.Join(e.h.Lines, "\n"), share)
		budget -= len(text)
		b.WriteString(text + "\n")
	}
	return b.String(), refs
}

// guideContract says how many stops the guide has room for, by the size
// of the change.
func guideContract(hunks, files int) string {
	stops := "5 to 9 stops"
	switch {
	case hunks <= 4:
		stops = "at most 2 stops"
	case hunks <= 12 && files <= 4:
		stops = "at most 3 stops"
	case hunks <= 32 && files <= 8:
		stops = "at most 5 stops"
	}
	return `Write a guided review of this change: chapters of stops a reviewer reads in order, the core change first, then what follows from it.
- Use ` + stops + `, in at most 6 chapters. Fewer is better when the change is small.
- A chapter is an idea, not a file. Its title is one or two words.
- A stop's title is a short phrase of what it does ("Retry failed uploads"), never a file name.
- A stop's summary is one or two plain sentences: what the hunks do and why it matters, and anything a reviewer should check. Use backticks for code.
- importance is critical for what could break things, context for what only supports the rest, normal otherwise.
- A stop lists the aliases of its hunks (h1, h2…) in reading order, across files when they belong together. Hunk boundaries are not stop boundaries.
- Leave out hunks of formatting, docs, tests that only follow the change, fixtures and other mechanical edits; they are shown as other changes.
- title is the change in a few words; summary is two or three sentences on what the pull request does.`
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "\n…"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// resolve maps the stops' aliases to hunks, drops what names none, and
// keeps the hunks no stop shows as others, in the diff's order.
func (g *guide) resolve(refs map[string]hunkRef, patches []editor.FilePatch) {
	shown := map[hunkRef]bool{}
	for c := range g.Chapters {
		ch := &g.Chapters[c]
		stops := ch.Stops[:0]
		for _, s := range ch.Stops {
			s.refs = nil
			for _, alias := range s.Hunks {
				if ref, ok := refs[strings.TrimSpace(alias)]; ok && !shown[ref] {
					shown[ref] = true
					s.refs = append(s.refs, ref)
				}
			}
			if len(s.refs) > 0 {
				stops = append(stops, s)
			}
		}
		ch.Stops = stops
	}
	chapters := g.Chapters[:0]
	for _, ch := range g.Chapters {
		if len(ch.Stops) > 0 {
			chapters = append(chapters, ch)
		}
	}
	g.Chapters = chapters
	g.others = nil
	for _, p := range patches {
		name := either(p.NewName != "", p.NewName, p.OldName)
		for i := range p.Hunks {
			if ref := (hunkRef{name, i}); !shown[ref] {
				g.others = append(g.others, ref)
			}
		}
	}
}

// guideAgent is a coding agent's CLI that writes guides.
type guideAgent struct {
	name string
	path string
}

func findGuideAgent() (guideAgent, error) {
	home, _ := os.UserHomeDir()
	for _, a := range []struct {
		name string
		bin  string
		dirs []string
	}{
		{"Claude", "claude", []string{filepath.Join(home, ".local/bin"), filepath.Join(home, ".claude/local"), "/opt/homebrew/bin", "/usr/local/bin"}},
		{"Codex", "codex", []string{filepath.Join(home, ".local/bin"), "/opt/homebrew/bin", "/usr/local/bin"}},
	} {
		if path, err := exec.LookPath(a.bin); err == nil {
			return guideAgent{a.name, path}, nil
		}
		// Apps opened from Finder inherit a minimal PATH.
		dirs := a.dirs
		if nvm, _ := filepath.Glob(filepath.Join(home, ".nvm/versions/node/*/bin")); len(nvm) > 0 {
			dirs = append(dirs, nvm[len(nvm)-1])
		}
		for _, dir := range dirs {
			path := filepath.Join(dir, a.bin)
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return guideAgent{a.name, path}, nil
			}
		}
	}
	return guideAgent{}, errors.New("Guided review needs the Claude Code or Codex CLI. Install one and sign in, then try again.")
}

// guideTimeout gives a larger change longer, from a minute and a half to
// five minutes.
func guideTimeout(hunks int) time.Duration {
	return min(90*time.Second+time.Duration(hunks)*2*time.Second, 5*time.Minute)
}

// writeGuide asks the agent for a guide of the digest. It runs in an empty
// directory with no tools, so that the agent reads no project's rules and
// changes nothing.
func writeGuide(ctx context.Context, agent guideAgent, digest string, hunks int) (*guide, error) {
	ctx, cancel := context.WithTimeout(ctx, guideTimeout(hunks))
	defer cancel()
	dir, err := os.MkdirTemp("", "ghui-guide-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	var cmd *exec.Cmd
	out := filepath.Join(dir, "guide.json")
	switch agent.name {
	case "Codex":
		schema := filepath.Join(dir, "schema.json")
		if err := os.WriteFile(schema, []byte(guideSchema), 0o600); err != nil {
			return nil, err
		}
		cmd = exec.CommandContext(ctx, agent.path, "exec", "--sandbox", "read-only", "--ephemeral", "--skip-git-repo-check",
			"--cd", dir, "--output-schema", schema, "--output-last-message", out, "-")
		digest = guideSystemPrompt + "\n\n" + digest
	default:
		cmd = exec.CommandContext(ctx, agent.path, "-p", "--output-format", "json", "--json-schema", guideSchema,
			"--model", "sonnet", "--permission-mode", "dontAsk", "--no-session-persistence", "--tools", "",
			"--strict-mcp-config", "--disable-slash-commands", "--setting-sources", "", "--system-prompt", guideSystemPrompt)
	}
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(agent.path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.Stdin = strings.NewReader(digest)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("%s took too long to write the guide.", agent.name)
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return nil, fmt.Errorf("%s could not write the guide: %s", agent.name, ellipsize(either(msg != "", msg, err.Error()), 300))
	}
	if agent.name == "Codex" {
		data, err := os.ReadFile(out)
		if err != nil {
			return nil, fmt.Errorf("Codex wrote no guide: %v", err)
		}
		return decodeGuide(data)
	}
	return decodeClaudeGuide(stdout.Bytes())
}

func decodeClaudeGuide(data []byte) (*guide, error) {
	var r struct {
		IsError          bool            `json:"is_error"`
		Result           string          `json:"result"`
		StructuredOutput json.RawMessage `json:"structured_output"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("Could not read Claude's answer: %v", err)
	}
	if r.IsError {
		return nil, fmt.Errorf("Claude could not write the guide: %s", ellipsize(r.Result, 300))
	}
	if len(r.StructuredOutput) > 0 && string(r.StructuredOutput) != "null" {
		return decodeGuide(r.StructuredOutput)
	}
	return decodeGuide([]byte(r.Result))
}

func decodeGuide(data []byte) (*guide, error) {
	var g guide
	if err := json.Unmarshal(data, &g); err != nil {
		return nil, fmt.Errorf("The guide was not valid JSON: %v", err)
	}
	return &g, nil
}
