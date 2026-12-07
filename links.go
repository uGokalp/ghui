package main

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type GithubDestination struct {
	Repo        Repository
	Kind        ItemKind
	Number      int
	NeedsLookup bool
	Diff        bool
	// Guide opens the pull request's guide, in place of its files.
	Guide bool
}

func parseIssueNumber(s string) (int, bool) {
	if s == "" || len(s) > 10 {
		return 0, false
	}
	for _, ch := range []byte(s) {
		if ch < '0' || ch > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 || n > 2147483647 {
		return 0, false
	}
	return int(n), true
}

// Keep unsupported pages in the browser rather than losing their destination.
func parseGithubDestination(target string) (GithubDestination, error) {
	u, err := url.Parse(target)
	if err != nil {
		return GithubDestination{}, err
	}
	host := strings.ToLower(u.Host)
	if (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ghui") || (host != "github.com" && host != "www.github.com") || u.User != nil {
		return GithubDestination{}, errors.New("Expected a GitHub repository, issue, or pull request URL.")
	}
	// Preserve anchors and list filters that ghui cannot represent yet.
	if u.Fragment != "" {
		return GithubDestination{}, errors.New("This GitHub anchor opens in your browser.")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return GithubDestination{}, errors.New("This GitHub page is not supported by ghui.")
	}
	if len(parts) <= 3 && u.RawQuery != "" {
		return GithubDestination{}, errors.New("This GitHub list filter opens in your browser.")
	}
	repo, err := parseRepository(parts[0] + "/" + parts[1])
	if err != nil {
		return GithubDestination{}, err
	}
	if len(parts) == 2 {
		return GithubDestination{Repo: repo}, nil
	}
	if parts[2] != "issues" && parts[2] != "pull" && parts[2] != "pulls" {
		return GithubDestination{}, errors.New("This GitHub page is not supported by ghui.")
	}
	kind := KindPRs
	if parts[2] == "issues" {
		kind = KindIssues
	}
	if len(parts) == 3 {
		return GithubDestination{Repo: repo, Kind: kind}, nil
	}
	number, ok := parseIssueNumber(parts[3])
	if !ok {
		return GithubDestination{}, errors.New("Invalid GitHub issue or pull request number.")
	}
	guide := len(parts) == 5 && parts[4] == "guide" && u.Scheme == "ghui"
	if parts[2] == "pulls" || len(parts) > 5 || (len(parts) == 5 && (kind != KindPRs || parts[4] != "files" && !guide)) {
		return GithubDestination{}, errors.New("This GitHub page is not supported by ghui.")
	}
	return GithubDestination{Repo: repo, Kind: kind, Number: number, NeedsLookup: kind == KindIssues, Diff: len(parts) == 5, Guide: guide}, nil
}

type DiscussionReference struct {
	Number      int
	Kind        ItemKind
	NeedsLookup bool
}

func localDiscussionReference(target string, repo Repository) (DiscussionReference, bool) {
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.ToLower(u.Host) != "github.com" || u.Fragment != "" || u.RawQuery != "" {
		return DiscussionReference{}, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 4 || !strings.EqualFold(parts[0], repo.Owner) || !strings.EqualFold(parts[1], repo.Name) || (parts[2] != "issues" && parts[2] != "pull") {
		return DiscussionReference{}, false
	}
	number, ok := parseIssueNumber(parts[3])
	if !ok {
		return DiscussionReference{}, false
	}
	kind := KindPRs
	if parts[2] == "issues" {
		kind = KindIssues
	}
	return DiscussionReference{Number: number, Kind: kind, NeedsLookup: kind == KindIssues}, true
}

func parsePRNumber(text string) (int, error) {
	n, ok := parseIssueNumber(strings.TrimPrefix(strings.TrimSpace(text), "#"))
	if !ok {
		return 0, errors.New("Enter a valid PR number greater than zero.")
	}
	return n, nil
}

var (
	issueReference = regexp.MustCompile(`(^|[^\w/#&])((?:[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+)?#[0-9]+)\b`)
	htmlComment    = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlImage      = regexp.MustCompile(`(?i)<img\s[^>]*>`)
	htmlAttr       = regexp.MustCompile(`(?i)(src|alt)\s*=\s*("([^"]*)"|'([^']*)')`)
	codeSpan       = regexp.MustCompile("`+[^`]*`+")
	markdownLink   = regexp.MustCompile(`\[[^\]]*\]\([^)]*\)|<https?://[^>]*>|https?://\S+`)
)

var bracketRemover = strings.NewReplacer("[", "", "]", "")

func hasIssueReferenceCandidate(s string) bool {
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '#' {
			next := s[i+1]
			if next >= '0' && next <= '9' {
				return true
			}
		}
	}
	return false
}

// discussionMarkdown prepares a body for the Markdown view: HTML comments
// go, <img> tags become images, and #123 or owner/repo#123 references become
// links that open inside the app. Fenced code stays as written.
func discussionMarkdown(body string, repo Repository) string {
	if !strings.Contains(body, "```") && !strings.Contains(body, "~~~") {
		return prose(body, repo)
	}
	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines))
	start := 0
	flush := func(end int) {
		if start < end {
			out = append(out, prose(strings.Join(lines[start:end], "\n"), repo))
		}
	}
	fence := ""
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " ")
		switch {
		case fence != "":
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			out = append(out, line)
			start = i + 1
		case strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~"):
			flush(i)
			fence = trimmed[:3]
			out = append(out, line)
			start = i + 1
		}
	}
	flush(len(lines))
	return strings.Join(out, "\n")
}

// prose prepares Markdown outside fenced code.
func prose(text string, repo Repository) string {
	if strings.Contains(text, "<!--") {
		text = htmlComment.ReplaceAllString(text, "")
	}
	if containsFold(text, "<img") {
		text = htmlImage.ReplaceAllStringFunc(text, func(tag string) string {
			var src, alt string
			for _, m := range htmlAttr.FindAllStringSubmatch(tag, -1) {
				value := m[3] + m[4]
				if strings.EqualFold(m[1], "src") {
					src = value
				} else {
					alt = value
				}
			}
			if src == "" {
				return tag
			}
			return "![" + bracketRemover.Replace(alt) + "](" + strings.ReplaceAll(src, " ", "%20") + ")"
		})
	}
	if !hasIssueReferenceCandidate(text) {
		return text
	}
	lines := strings.Split(text, "\n")
	changed := false
	for i, line := range lines {
		if !strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "\t") && hasIssueReferenceCandidate(line) {
			linked := linkReferences(line, repo)
			if linked != line {
				lines[i] = linked
				changed = true
			}
		}
	}
	if !changed {
		return text
	}
	return strings.Join(lines, "\n")
}

func linkReferences(line string, repo Repository) string {
	if !hasIssueReferenceCandidate(line) {
		return line
	}
	var skip [][]int
	if strings.IndexByte(line, '`') >= 0 {
		skip = append(skip, codeSpan.FindAllStringIndex(line, -1)...)
	}
	if strings.IndexByte(line, '[') >= 0 || strings.Contains(line, "http") {
		skip = append(skip, markdownLink.FindAllStringIndex(line, -1)...)
	}
	inside := func(at int) bool {
		for _, r := range skip {
			if at >= r[0] && at < r[1] {
				return true
			}
		}
		return false
	}
	matches := issueReference.FindAllStringSubmatchIndex(line, -1)
	if len(matches) == 0 {
		return line
	}
	var b strings.Builder
	repoStr := ""
	last := 0
	for _, m := range matches {
		start, end := m[4], m[5]
		if inside(start) {
			continue
		}
		if last == 0 {
			b.Grow(len(line) + len(matches)*40)
			repoStr = repo.String()
		}
		ref := line[start:end]
		slash := strings.IndexByte(ref, '#')
		target := repoStr
		if slash > 0 {
			target = ref[:slash]
		}
		number := ref[slash+1:]
		b.WriteString(line[last:start])
		b.WriteByte('[')
		b.WriteString(ref)
		b.WriteString("](https://github.com/")
		b.WriteString(target)
		b.WriteString("/issues/")
		b.WriteString(number)
		b.WriteByte(')')
		last = end
	}
	if last == 0 {
		return line
	}
	b.WriteString(line[last:])
	return b.String()
}

// isAttachment tells whether address is a file uploaded to a discussion,
// which GitHub serves to its signed-in readers: gh api fetches it as is.
func isAttachment(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || strings.ToLower(u.Host) != "github.com" {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	return len(parts) == 3 && parts[0] == "user-attachments" && parts[1] == "assets" && parts[2] != "" && u.RawQuery == "" && u.Fragment == ""
}

// repositoryFile is a file a GitHub address points to in a repository, as
// an image in a discussion often does: ref and path are joined, as a
// branch's name may itself have slashes.
type repositoryFile struct {
	repo       Repository
	refAndPath []string
}

// parseRepositoryFile reads github.com/o/r/blob/<ref>/<path>?raw=true,
// github.com/o/r/raw/<ref>/<path> and raw.githubusercontent.com/o/r/<ref>/<path>.
func parseRepositoryFile(address string) (repositoryFile, bool) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return repositoryFile{}, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch strings.ToLower(u.Host) {
	case "github.com", "www.github.com":
		if len(parts) < 5 || parts[2] != "raw" && (parts[2] != "blob" || u.Query().Get("raw") != "true") {
			return repositoryFile{}, false
		}
		parts = append(parts[:2:2], parts[3:]...)
	case "raw.githubusercontent.com":
		if len(parts) < 4 {
			return repositoryFile{}, false
		}
	default:
		return repositoryFile{}, false
	}
	repo, err := parseRepository(parts[0] + "/" + parts[1])
	if err != nil || slices.ContainsFunc(parts[2:], func(p string) bool { return p == "" || p == "." || p == ".." }) {
		return repositoryFile{}, false
	}
	return repositoryFile{repo, parts[2:]}, true
}

// contentsArgs asks gh for the file's bytes, taking its first refSegments
// segments as the ref.
func (f repositoryFile) contentsArgs(refSegments int) []string {
	path := make([]string, 0, len(f.refAndPath)-refSegments)
	for _, p := range f.refAndPath[refSegments:] {
		path = append(path, url.PathEscape(p))
	}
	ref := strings.Join(f.refAndPath[:refSegments], "/")
	return []string{"api", "-H", "Accept: application/vnd.github.raw",
		"repos/" + f.repo.String() + "/contents/" + strings.Join(path, "/") + "?ref=" + url.QueryEscape(ref)}
}
