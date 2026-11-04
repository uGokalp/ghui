package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	firstIssueBatch = 15
	pageSize        = 50
)

var sortOptions = []string{"Newest", "Oldest", "Most commented", "Least commented", "Recently updated", "Least recently updated"}

type ItemKind int

const (
	KindIssues ItemKind = iota
	KindPRs
)

func (k ItemKind) Label() string {
	if k == KindPRs {
		return "PRs"
	}
	return "Issues"
}

func (k ItemKind) Singular() string {
	if k == KindPRs {
		return "Pull request"
	}
	return "Issue"
}

func (k ItemKind) Plural() string {
	if k == KindPRs {
		return "pull requests"
	}
	return "issues"
}

func (k ItemKind) key() string {
	if k == KindPRs {
		return "prs"
	}
	return "issues"
}

type Repository struct {
	Owner string
	Name  string
}

func (r Repository) String() string { return r.Owner + "/" + r.Name }

func (r Repository) lower() string { return strings.ToLower(r.String()) }

func (r Repository) url() string { return "https://github.com/" + r.String() }

func parseRepository(value string) (Repository, error) {
	parts := strings.Split(value, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Repository{}, fmt.Errorf("Expected a repository in OWNER/REPO format, for example vlang/v.")
	}
	for _, part := range parts {
		for _, ch := range []byte(part) {
			if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_' || ch == '.') {
				return Repository{}, fmt.Errorf("Repository names may contain letters, numbers, hyphens, underscores and dots.")
			}
		}
		if part == "." || part == ".." {
			return Repository{}, fmt.Errorf("Expected a repository in OWNER/REPO format.")
		}
	}
	return Repository{Owner: parts[0], Name: parts[1]}, nil
}

type Label struct {
	Name  string
	Color string
}

type ReactionGroup struct {
	Content          string
	Total            int
	Users            []string
	ViewerHasReacted bool
}

type Issue struct {
	Kind        ItemKind
	Number      int
	Title       string
	Body        string `json:",omitempty"`
	URL         string
	State       string
	StateReason string
	CreatedAt   string
	UpdatedAt   string
	Author      string
	// AuthorAvatar is the address of the author's picture.
	AuthorAvatar string `json:",omitempty"`
	AuthorBot    bool   `json:",omitempty"`
	Labels       []Label
	Assignees    []string
	Milestone    string
	Comments     int
	Reactions    []ReactionGroup
	IsDraft      bool
	Mergeable    string
	BaseRef      string
	HeadRef      string
	HeadOID      string
	MergedAt     string
	MergedBy     string
	Additions    int
	Deletions    int
	ChangedFiles int
	// Pull requests only: who the author is to the repository (MEMBER,
	// CONTRIBUTOR…), the review's verdict, the issues it closes, and the
	// CI of its last commit, overall and, on its page, check by check.
	AuthorAssociation string  `json:",omitempty"`
	ReviewDecision    string  `json:",omitempty"`
	LinkedIssues      int     `json:",omitempty"`
	CIState           string  `json:",omitempty"`
	Checks            []Check `json:",omitempty"`
}

type Check struct {
	Name, Workflow, State, URL string
}

func (i Issue) githubURL(repo Repository) string {
	if i.URL != "" {
		return i.URL
	}
	path := "issues"
	if i.Kind == KindPRs {
		path = "pull"
	}
	return fmt.Sprintf("https://github.com/%s/%s/%d", repo, path, i.Number)
}

// Codex's review bot reacts with a thumbs up when it finds no issues.
func (i Issue) codexReviewPassed() bool {
	if i.Kind != KindPRs {
		return false
	}
	for _, g := range i.Reactions {
		if g.Content != "THUMBS_UP" {
			continue
		}
		return slices.ContainsFunc(g.Users, func(u string) bool { return strings.Contains(strings.ToLower(u), "codex") })
	}
	return false
}

func (i Issue) listState() string {
	if i.State == "MERGED" {
		return "CLOSED"
	}
	return i.State
}

func (i Issue) hasMergeConflicts() bool {
	return i.Kind == KindPRs && i.State == "OPEN" && i.Mergeable == "CONFLICTING"
}

func (i Issue) status() string {
	switch {
	case i.State == "":
		return "Loading"
	case i.State == "MERGED":
		return "Merged"
	case i.State == "CLOSED":
		return "Closed"
	case i.IsDraft:
		return "Draft"
	}
	return "Open"
}

func (i Issue) updatedAt() string {
	if i.UpdatedAt != "" {
		return i.UpdatedAt
	}
	return i.CreatedAt
}

func authorName(login string) string {
	if login == "" {
		return "ghost"
	}
	return login
}

type IssuePage struct {
	Issues       []Issue
	Supplemental []Issue
	OpenCount    int
	ClosedCount  int
	HasNext      bool
	Cursor       string
}

func sortIssues(source []Issue, sort string) []Issue {
	issues := slices.Clone(source)
	cmp := compareNewest
	switch sort {
	case "Oldest":
		cmp = compareOldest
	case "Recently updated":
		cmp = compareUpdated
	case "Least recently updated":
		cmp = func(a, b Issue) int { return -compareUpdated(a, b) }
	case "Most commented":
		cmp = func(a, b Issue) int {
			if a.Comments != b.Comments {
				return b.Comments - a.Comments
			}
			return compareNewest(a, b)
		}
	case "Least commented":
		cmp = func(a, b Issue) int {
			if a.Comments != b.Comments {
				return a.Comments - b.Comments
			}
			return compareNewest(a, b)
		}
	}
	slices.SortStableFunc(issues, cmp)
	return issues
}

func compareKeys(a, b string, an, bn int) int {
	if c := strings.Compare(a, b); c != 0 {
		return c
	}
	return an - bn
}

func compareOldest(a, b Issue) int { return compareKeys(a.CreatedAt, b.CreatedAt, a.Number, b.Number) }

func compareNewest(a, b Issue) int { return -compareOldest(a, b) }

func compareUpdated(a, b Issue) int {
	return -compareKeys(a.updatedAt(), b.updatedAt(), a.Number, b.Number)
}

func mergeIssues(first, second []Issue) []Issue {
	issues := slices.Clone(first)
	seen := map[int]bool{}
	for _, i := range issues {
		seen[i.Number] = true
	}
	for _, i := range second {
		if !seen[i.Number] {
			issues = append(issues, i)
			seen[i.Number] = true
		}
	}
	return issues
}

// Prefer the newest metadata when the two independent reads overlap.
func mergeRecentPRs(canonical, recent []Issue) []Issue {
	issues := slices.Clone(canonical)
	index := make(map[int]int, len(issues))
	for i, issue := range issues {
		index[issue.Number] = i
	}
	for _, issue := range recent {
		i, found := index[issue.Number]
		if !found {
			index[issue.Number] = len(issues)
			issues = append(issues, issue)
			continue
		}
		existing := issues[i]
		if issue.updatedAt() > existing.updatedAt() ||
			(issue.updatedAt() == existing.updatedAt() && issue.State == "MERGED" && existing.State != "MERGED") {
			issues[i] = issue
		}
	}
	return issues
}

func filterIssues(issues []Issue, keep func(Issue) bool) []Issue {
	out := make([]Issue, 0, len(issues))
	for _, i := range issues {
		if keep(i) {
			out = append(out, i)
		}
	}
	return out
}

func numbersOf(issues []Issue) map[int]bool {
	m := make(map[int]bool, len(issues))
	for _, i := range issues {
		m[i.Number] = true
	}
	return m
}

func relativeTime(source string, now time.Time) string {
	created, err := time.Parse(time.RFC3339, source)
	if err != nil {
		return "at an unknown time"
	}
	s := int64(now.Sub(created).Seconds())
	switch {
	case s < 60:
		return "just now"
	case s < 3600:
		return fmt.Sprintf("%dm ago", s/60)
	case s < 86400:
		return fmt.Sprintf("%dh ago", s/3600)
	case s < 2592000:
		return fmt.Sprintf("%dd ago", s/86400)
	case s < 31536000:
		return fmt.Sprintf("%dmo ago", s/2592000)
	}
	return fmt.Sprintf("%dy ago", s/31536000)
}

func formatCount(n int) string {
	digits := strconv.Itoa(n)
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	return b.String()
}

func nowRFC3339() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}
