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
	// What the page's panel shows: reviewers (pull requests), participants,
	// and the pictures of the people on it by login.
	Reviewers    []Reviewer        `json:",omitempty"`
	Participants []string          `json:",omitempty"`
	Avatars      map[string]string `json:",omitempty"`
}

type Check struct {
	Name, Workflow, State, URL string
}

var boxedInts [16384]any

func init() {
	for i := range boxedInts {
		boxedInts[i] = i
	}
}

func boxedInt(n int) any {
	if n >= 0 && n < len(boxedInts) {
		return boxedInts[n]
	}
	return n
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func asciiLower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b | 0x20
	}
	return b
}

// containsFold reports whether s contains lowerNeedle (already lowercased),
// without allocating on ASCII inputs.
func containsFold(s, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	if !isASCII(s) || !isASCII(lowerNeedle) {
		return strings.Contains(strings.ToLower(s), lowerNeedle)
	}
	first := lowerNeedle[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		if asciiLower(s[i]) != first {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			if asciiLower(s[i+j]) != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func parsePositiveInt(s string) (int, bool) {
	if s == "" || s[0] < '1' || s[0] > '9' {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		if n > (1<<30)/10 {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

func (i Issue) githubURL(repo Repository) string {
	if i.URL != "" {
		return i.URL
	}
	path := "issues"
	if i.Kind == KindPRs {
		path = "pull"
	}
	return "https://github.com/" + repo.Owner + "/" + repo.Name + "/" + path + "/" + strconv.Itoa(i.Number)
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
		return slices.ContainsFunc(g.Users, func(u string) bool { return containsFold(u, "codex") })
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

func parseDigits(s string) (int, bool) {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, true
}

func parseRFC3339(source string) (time.Time, error) {
	if len(source) == 20 && source[4] == '-' && source[7] == '-' && source[10] == 'T' && source[13] == ':' && source[16] == ':' && source[19] == 'Z' {
		y, okY := parseDigits(source[0:4])
		mo, okMo := parseDigits(source[5:7])
		d, okD := parseDigits(source[8:10])
		h, okH := parseDigits(source[11:13])
		mi, okMi := parseDigits(source[14:16])
		se, okSe := parseDigits(source[17:19])
		if okY && okMo && okD && okH && okMi && okSe && mo >= 1 && mo <= 12 && d >= 1 && d <= 31 && h <= 23 && mi <= 59 && se <= 60 {
			t := time.Date(y, time.Month(mo), d, h, mi, se, 0, time.UTC)
			if t.Month() == time.Month(mo) && t.Day() == d {
				return t, nil
			}
		}
	}
	return time.Parse(time.RFC3339, source)
}

func relativeTime(source string, now time.Time) string {
	created, err := parseRFC3339(source)
	if err != nil {
		return "at an unknown time"
	}
	s := int64(now.Sub(created).Seconds())
	switch {
	case s < 60:
		return "just now"
	case s < 3600:
		return strconv.FormatInt(s/60, 10) + "m ago"
	case s < 86400:
		return strconv.FormatInt(s/3600, 10) + "h ago"
	case s < 2592000:
		return strconv.FormatInt(s/86400, 10) + "d ago"
	case s < 31536000:
		return strconv.FormatInt(s/2592000, 10) + "mo ago"
	}
	return strconv.FormatInt(s/31536000, 10) + "y ago"
}

func formatCount(n int) string {
	if n > -1000 && n < 1000 {
		return strconv.Itoa(n)
	}
	digits := strconv.Itoa(n)
	var b strings.Builder
	b.Grow(len(digits) + len(digits)/3)
	for i := 0; i < len(digits); i++ {
		if i > 0 && digits[i-1] != '-' && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(digits[i])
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
