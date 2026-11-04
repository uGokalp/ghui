package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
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
	// Agent wrote it; others are the hunks no stop shows.
	Agent  string `json:"agent,omitempty"`
	others []hunkRef
}

type guideChapter struct {
	Title string      `json:"title"`
	Stops []guideStop `json:"stops"`
}

type guideStop struct {
	Title      string `json:"title"`
	Summary    string `json:"summary"`
	Importance string `json:"importance"`
	// Hunks are the aliases the agent names, and Refs the hunks they are.
	Hunks []string  `json:"hunks,omitempty"`
	Refs  []hunkRef `json:"refs,omitempty"`
}

// hunkRef is a hunk of the pull request: its file's name, and its index
// in the file's patch as GitHub sent it.
type hunkRef struct {
	File string `json:"file"`
	Hunk int    `json:"hunk"`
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
			ref := hunkRef{File: f.name, Hunk: i}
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
		if e.ref.File != file {
			file = e.ref.File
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

// resolve maps the stops' aliases to hunks, then places them.
func (g *guide) resolve(refs map[string]hunkRef, patches []editor.FilePatch) {
	for c := range g.Chapters {
		for i := range g.Chapters[c].Stops {
			s := &g.Chapters[c].Stops[i]
			s.Refs = nil
			for _, alias := range s.Hunks {
				if ref, ok := refs[strings.TrimSpace(alias)]; ok {
					s.Refs = append(s.Refs, ref)
				}
			}
			s.Hunks = nil
		}
	}
	g.place(patches)
}

// place keeps the hunks the diff has, each in its first stop, drops what
// shows none, and keeps the hunks no stop shows as others, in the diff's
// order.
func (g *guide) place(patches []editor.FilePatch) {
	exists := map[hunkRef]bool{}
	for _, p := range patches {
		name := either(p.NewName != "", p.NewName, p.OldName)
		for i := range p.Hunks {
			exists[hunkRef{name, i}] = true
		}
	}
	shown := map[hunkRef]bool{}
	chapters := g.Chapters[:0]
	for _, ch := range g.Chapters {
		stops := ch.Stops[:0]
		for _, s := range ch.Stops {
			refs := s.Refs[:0]
			for _, ref := range s.Refs {
				if exists[ref] && !shown[ref] {
					shown[ref] = true
					refs = append(refs, ref)
				}
			}
			if s.Refs = refs; len(refs) > 0 {
				stops = append(stops, s)
			}
		}
		if ch.Stops = stops; len(stops) > 0 {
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

// guideTimeout gives a larger change longer, from a minute and a half to
// five minutes.
func guideTimeout(hunks int) time.Duration {
	return min(90*time.Second+time.Duration(hunks)*2*time.Second, 5*time.Minute)
}

// writeGuide asks the agent for a guide of the digest. It runs in an empty
// directory, so that the agent reads no project's rules.
func writeGuide(ctx context.Context, agent guideAgent, digest string, hunks int) (*guide, error) {
	ctx, cancel := context.WithTimeout(ctx, guideTimeout(hunks))
	defer cancel()
	dir, err := os.MkdirTemp("", "ghui-guide-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	data, err := agent.write(ctx, dir, digest)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("%s took too long to write the guide.", agent.Name())
		}
		return nil, err
	}
	g, err := decodeGuide(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", agent.Name(), err)
	}
	g.Agent = agent.Name()
	return g, nil
}

func decodeGuide(data []byte) (*guide, error) {
	var g guide
	if err := json.Unmarshal(extractJSON(data), &g); err != nil {
		return nil, fmt.Errorf("The guide was not valid JSON: %v", err)
	}
	return &g, nil
}

// extractJSON is the object in an agent's answer, without the prose or
// code fence some agents put around it.
func extractJSON(data []byte) []byte {
	start, end := bytes.IndexByte(data, '{'), bytes.LastIndexByte(data, '}')
	if start < 0 || end < start {
		return data
	}
	return data[start : end+1]
}
