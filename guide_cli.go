package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/editor"
)

const guideUsage = `Usage: ghui guide PULL_REQUEST [--agent claude|codex|pi | --file FILE|-] [--open]

  ghui guide vlang/v#42                 Print the brief for an agent to write the guide
  ghui guide vlang/v#42 --file g.json   Save the guide an agent wrote (- reads it from input)
  ghui guide vlang/v#42 --agent pi      Have ghui ask Claude, Codex or Pi, and save the guide
  ghui guide URL --open                 ...then open it in ghui

PULL_REQUEST is OWNER/REPO#NUMBER or the pull request's URL. A guide is
kept for the pull request's head commit; the app shows it under Files,
Guide.`

// guideCommand is ghui guide: an agent the user runs writes the guide from
// the brief it prints, or ghui has one of its agents write it, and the
// guide is kept for the app.
func guideCommand(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(stdout, guideUsage)
		return 0
	}
	repo, number, err := parsePullRequestRef(args[0])
	if err != nil {
		return fail(err)
	}
	var file, agentID string
	useAgent, open := false, false
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--file", "--agent":
			if i+1 >= len(args) {
				return fail(fmt.Errorf("%s needs a value.\n\n%s", args[i], guideUsage))
			}
			if args[i] == "--file" {
				file = args[i+1]
			} else {
				useAgent, agentID = true, either(args[i+1] == "auto", "", args[i+1])
			}
			i++
		case "--open":
			open = true
		default:
			return fail(fmt.Errorf("Unknown option %s.\n\n%s", args[i], guideUsage))
		}
	}
	if file != "" && useAgent {
		return fail(errors.New("Choose --file or --agent, not both."))
	}
	ctx := context.Background()
	issue, err := fetchGuidePullRequest(ctx, repo, number)
	if err != nil {
		return fail(err)
	}
	text, err := fetchPullRequestDiff(ctx, repo, number)
	if err != nil {
		return fail(err)
	}
	patches, err := editor.ParsePatch(text)
	if err != nil {
		return fail(err)
	}
	digest, refs := guideDigest(issue, repo, patches)
	ref := fmt.Sprintf("%s#%d", repo, number)
	var g *guide
	switch {
	case file != "":
		data, err := readGuideFile(file, stdin)
		if err != nil {
			return fail(err)
		}
		if g, err = decodeGuide(data); err != nil {
			return fail(err)
		}
		if g.Agent == "" {
			g.Agent = "your agent"
		}
	case useAgent:
		agent, err := findGuideAgent(agentID)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stderr, "%s is reading %s…\n", agent.Name(), plural(len(refs), "change"))
		if g, err = writeGuide(ctx, agent, digest, len(refs)); err != nil {
			return fail(err)
		}
	default:
		fmt.Fprint(stdout, guideBrief(ref, digest))
		return 0
	}
	g.resolve(refs, patches)
	if len(g.Chapters) == 0 {
		return fail(errors.New("The guide names none of the pull request's hunks: each stop's hunks must be aliases from the brief (h1, h2…)."))
	}
	if err := storeGuide(guideKey(repo, number, issue.HeadOID), g); err != nil {
		return fail(fmt.Errorf("The guide could not be saved: %v", err))
	}
	fmt.Fprintf(stdout, "Saved the guide of %s: %s in %s, %s set aside.\n", ref, plural(len(g.stops()), "stop"),
		plural(len(g.Chapters), "chapter"), plural(len(g.others), "other change"))
	link := fmt.Sprintf("ghui://github.com/%s/pull/%d/guide", repo, number)
	if open {
		if err := exec.Command("open", link).Run(); err != nil {
			return fail(fmt.Errorf("Could not open ghui: %v", err))
		}
		return 0
	}
	fmt.Fprintf(stdout, "Open it in ghui under Files, Guide, or with: open %s\n", link)
	return 0
}

// parsePullRequestRef reads OWNER/REPO#NUMBER or a pull request's URL.
func parsePullRequestRef(s string) (Repository, int, error) {
	if strings.Contains(s, "://") {
		d, err := parseGithubDestination(s)
		if err != nil || d.Kind != KindPRs || d.Number <= 0 {
			return Repository{}, 0, errors.New("Expected a pull request: OWNER/REPO#NUMBER or its URL.")
		}
		return d.Repo, d.Number, nil
	}
	name, num, ok := strings.Cut(s, "#")
	n, err := strconv.Atoi(num)
	if !ok || err != nil || n <= 0 {
		return Repository{}, 0, errors.New("Expected a pull request: OWNER/REPO#NUMBER or its URL.")
	}
	repo, err := parseRepository(name)
	return repo, n, err
}

func readGuideFile(file string, stdin io.Reader) ([]byte, error) {
	if file == "-" {
		return io.ReadAll(io.LimitReader(stdin, 4<<20))
	}
	return os.ReadFile(file)
}

// fetchGuidePullRequest is what the brief says of the pull request, and
// the head the guide is kept for.
func fetchGuidePullRequest(ctx context.Context, repo Repository, number int) (Issue, error) {
	out, err := runGH(ctx, "pr", "view", strconv.Itoa(number), "--repo", "github.com/"+repo.String(),
		"--json", "number,title,body,baseRefName,headRefName,headRefOid")
	if err != nil {
		return Issue{}, err
	}
	var r struct {
		Number      int    `json:"number"`
		Title       string `json:"title"`
		Body        string `json:"body"`
		BaseRefName string `json:"baseRefName"`
		HeadRefName string `json:"headRefName"`
		HeadRefOid  string `json:"headRefOid"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		return Issue{}, fmt.Errorf("Could not read the pull request: %v", err)
	}
	if r.HeadRefOid == "" {
		return Issue{}, errors.New("GitHub did not say the pull request's head commit.")
	}
	return Issue{Kind: KindPRs, Number: r.Number, Title: r.Title, Body: r.Body, BaseRef: r.BaseRefName, HeadRef: r.HeadRefName, HeadOID: r.HeadRefOid}, nil
}

// guideBrief is what an agent the user runs reads to write the guide: the
// task, the digest, the schema, and how to hand the guide back.
func guideBrief(ref, digest string) string {
	return "# Guided review of " + ref + "\n\n" +
		"Write a guided review of this pull request for ghui, a desktop review app. The digest below is the change; " +
		"you may read the repository for context, but name hunks only by the digest's aliases.\n\n" + digest + "\n\n" + guideInstructions() +
		"\n\nSave the JSON to a file, then run:\n\n    ghui guide " + ref + " --file FILE\n\n" +
		"or pipe it to `ghui guide " + ref + " --file -`. Add --open to show it in ghui.\n"
}
