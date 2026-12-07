package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Writes (closing, merging, marking ready, commenting) are never cancelled by
// navigation: their outcome always reaches the app.

func closeIssueArgs(repo Repository, issue Issue) ([]string, error) {
	if _, err := parseRepository(repo.String()); err != nil {
		return nil, err
	}
	if issue.Kind != KindIssues || issue.Number <= 0 || issue.State != "OPEN" {
		return nil, errors.New("Only open issues can be closed.")
	}
	return []string{"api", "--hostname", "github.com", "--method", "PATCH",
		fmt.Sprintf("repos/%s/issues/%d", repo, issue.Number), "-f", "state=closed", "-f", "state_reason=completed"}, nil
}

func restMessage(source, fallback string) error {
	var r struct {
		Message string `json:"message"`
	}
	json.Unmarshal([]byte(source), &r)
	if r.Message != "" {
		return errors.New(r.Message)
	}
	return errors.New(fallback)
}

func decodeClosedIssue(source string, issue Issue) (Issue, error) {
	var r struct {
		Number      int             `json:"number"`
		State       string          `json:"state"`
		StateReason string          `json:"state_reason"`
		UpdatedAt   string          `json:"updated_at"`
		PullRequest json.RawMessage `json:"pull_request"`
	}
	if err := json.Unmarshal([]byte(source), &r); err != nil {
		return Issue{}, fmt.Errorf("Could not read GitHub’s close issue response: %v", err)
	}
	if r.Number != issue.Number || r.State != "closed" || r.PullRequest != nil {
		return Issue{}, restMessage(source, "GitHub did not confirm that the issue was closed.")
	}
	issue.State = "CLOSED"
	issue.StateReason = strings.ToUpper(r.StateReason)
	if issue.StateReason == "" {
		issue.StateReason = "COMPLETED"
	}
	issue.UpdatedAt = r.UpdatedAt
	if issue.UpdatedAt == "" {
		issue.UpdatedAt = nowRFC3339()
	}
	return issue, nil
}

func closePRArgs(repo Repository, issue Issue) ([]string, error) {
	if _, err := parseRepository(repo.String()); err != nil {
		return nil, err
	}
	if issue.Kind != KindPRs || issue.Number <= 0 || issue.State != "OPEN" {
		return nil, errors.New("Only open pull requests can be closed without merging.")
	}
	return []string{"api", "--hostname", "github.com", "--method", "PATCH",
		fmt.Sprintf("repos/%s/pulls/%d", repo, issue.Number), "-f", "state=closed"}, nil
}

func decodeClosedPR(source string, issue Issue) (Issue, error) {
	var r struct {
		Number    int    `json:"number"`
		State     string `json:"state"`
		Merged    *bool  `json:"merged"`
		MergedAt  string `json:"merged_at"`
		UpdatedAt string `json:"updated_at"`
	}
	if err := json.Unmarshal([]byte(source), &r); err != nil {
		return Issue{}, fmt.Errorf("Could not read GitHub’s close pull request response: %v", err)
	}
	if r.Number != issue.Number || r.State != "closed" || r.Merged == nil {
		return Issue{}, restMessage(source, "GitHub did not confirm that the pull request was closed without merging.")
	}
	if *r.Merged || r.MergedAt != "" {
		return Issue{}, errors.New("The pull request has already been merged. Refresh the PR.")
	}
	issue.State, issue.StateReason = "CLOSED", ""
	issue.UpdatedAt = r.UpdatedAt
	if issue.UpdatedAt == "" {
		issue.UpdatedAt = nowRFC3339()
	}
	return issue, nil
}

func closeItem(repo Repository, issue Issue) (Issue, string, error) {
	argsFn, decode := closeIssueArgs, decodeClosedIssue
	if issue.Kind == KindPRs {
		argsFn, decode = closePRArgs, decodeClosedPR
	}
	args, err := argsFn(repo, issue)
	if err != nil {
		return Issue{}, "", err
	}
	out, err := runGH(context.Background(), args...)
	if err != nil {
		return Issue{}, "", err
	}
	closed, err := decode(out, issue)
	if err != nil {
		return Issue{}, "", err
	}
	storageError := ""
	if err := storeClosedItem(repo, closed); err != nil {
		storageError = err.Error()
	}
	return closed, storageError, nil
}

func markReadyArgs(repo Repository, issue Issue) ([]string, error) {
	if _, err := parseRepository(repo.String()); err != nil {
		return nil, err
	}
	if issue.Kind != KindPRs || issue.Number <= 0 || issue.State != "OPEN" || !issue.IsDraft {
		return nil, errors.New("Only open draft pull requests can be marked ready for review.")
	}
	return []string{"pr", "ready", strconv.Itoa(issue.Number), "--repo", "github.com/" + repo.String()}, nil
}

func markReady(repo Repository, issue Issue) (Issue, string, error) {
	args, err := markReadyArgs(repo, issue)
	if err != nil {
		return Issue{}, "", err
	}
	if _, err := runGH(context.Background(), args...); err != nil {
		return Issue{}, "", err
	}
	issue.IsDraft = false
	issue.UpdatedAt = nowRFC3339()
	storageError := ""
	if err := storeIssueBody(DetailRequest{Kind: KindPRs, Repo: repo, Number: issue.Number}, issue); err != nil {
		storageError = err.Error()
	}
	return issue, storageError, nil
}

const squashMergeMessageQuery = `query SquashMergeMessage($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      headRefOid mergeable
      viewerMergeBodyText(mergeType: SQUASH)
    }
  }
}`

func squashMergeArgs(repo Repository, issue Issue) ([]string, error) {
	if _, err := parseRepository(repo.String()); err != nil {
		return nil, err
	}
	if issue.Kind != KindPRs || issue.Number <= 0 || issue.State != "OPEN" || issue.IsDraft {
		return nil, errors.New("Only open, non-draft pull requests can be squash merged.")
	}
	if issue.HeadOID == "" {
		return nil, errors.New("Refresh the pull request to load its head commit before merging.")
	}
	if issue.hasMergeConflicts() {
		return nil, errors.New("Resolve merge conflicts and refresh before squash merging.")
	}
	return []string{"api", "--hostname", "github.com", "--method", "PUT",
		fmt.Sprintf("repos/%s/pulls/%d/merge", repo, issue.Number), "-f", "merge_method=squash", "-f", "sha=" + issue.HeadOID}, nil
}

func removeCommitCoauthors(message string) string {
	var lines []string
	removed := false
	for _, line := range strings.Split(strings.ReplaceAll(message, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "co-authored-by:") {
			removed = true
			continue
		}
		lines = append(lines, line)
	}
	if !removed {
		return message
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

func decodeSquashMergeMessage(source, expectedHead string) (string, error) {
	data, err := decodeGraphQL[struct {
		Repository *struct {
			PullRequest *struct {
				HeadRefOid          string  `json:"headRefOid"`
				Mergeable           string  `json:"mergeable"`
				ViewerMergeBodyText *string `json:"viewerMergeBodyText"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}](source)
	if err != nil {
		return "", err
	}
	if data.Repository == nil || data.Repository.PullRequest == nil || data.Repository.PullRequest.ViewerMergeBodyText == nil || data.Repository.PullRequest.HeadRefOid == "" {
		return "", errors.New("GitHub did not return the squash commit description.")
	}
	pr := data.Repository.PullRequest
	if pr.HeadRefOid != expectedHead {
		return "", errors.New("The head branch was modified. Refresh the PR before merging.")
	}
	if pr.Mergeable == "CONFLICTING" {
		return "", errors.New("Resolve merge conflicts and refresh before squash merging.")
	}
	return removeCommitCoauthors(*pr.ViewerMergeBodyText), nil
}

func decodeSquashMerge(source string) error {
	var r struct {
		Merged  bool   `json:"merged"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(source), &r); err != nil {
		return fmt.Errorf("Could not read GitHub’s merge response: %v", err)
	}
	if !r.Merged {
		if r.Message != "" {
			return errors.New(r.Message)
		}
		return errors.New("GitHub did not confirm that the pull request was merged.")
	}
	return nil
}

func squashMerge(repo Repository, issue Issue) (Issue, string, error) {
	args, err := squashMergeArgs(repo, issue)
	if err != nil {
		return Issue{}, "", err
	}
	out, err := runGH(context.Background(), graphqlArgs(squashMergeMessageQuery, "-f", "owner="+repo.Owner, "-f", "name="+repo.Name, "-F", "number="+strconv.Itoa(issue.Number))...)
	if err != nil {
		return Issue{}, "", err
	}
	message, err := decodeSquashMergeMessage(out, issue.HeadOID)
	if err != nil {
		return Issue{}, "", err
	}
	// Explicitly send even an empty body so GitHub does not regenerate co-authors.
	args = append(args, "-f", "commit_message="+message)
	response, err := runGH(context.Background(), args...)
	if err != nil {
		return Issue{}, "", fmt.Errorf("%v Refresh the PR before retrying.", err)
	}
	if err := decodeSquashMerge(response); err != nil {
		return Issue{}, "", err
	}
	mergedAt := nowRFC3339()
	issue.State, issue.MergedAt, issue.UpdatedAt = "MERGED", mergedAt, mergedAt
	storageError := ""
	if err := storeClosedItem(repo, issue); err != nil {
		storageError = err.Error()
	}
	return issue, storageError, nil
}

const mergeInfoQuery = `query MergeInfo($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) { state isDraft mergeable headRefOid }
  }
}`

const maxMergeInfoFetches = 6

type MergeInfo struct {
	HeadOID      string
	Mergeable    string
	MergeableNow bool
}

func decodeMergeInfo(source string) (MergeInfo, error) {
	data, err := decodeGraphQL[struct {
		Repository *struct {
			PullRequest *struct {
				State      string `json:"state"`
				IsDraft    bool   `json:"isDraft"`
				Mergeable  string `json:"mergeable"`
				HeadRefOid string `json:"headRefOid"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}](source)
	if err != nil {
		return MergeInfo{}, err
	}
	if data.Repository == nil || data.Repository.PullRequest == nil || data.Repository.PullRequest.HeadRefOid == "" {
		return MergeInfo{}, errors.New("GitHub did not return the head commit.")
	}
	pr := data.Repository.PullRequest
	open := pr.State == "OPEN" && !pr.IsDraft
	return MergeInfo{HeadOID: pr.HeadRefOid, Mergeable: pr.Mergeable, MergeableNow: open && pr.Mergeable != "CONFLICTING"}, nil
}

func fetchMergeInfo(ctx context.Context, repo Repository, number int) (MergeInfo, error) {
	out, err := runGH(ctx, graphqlArgs(mergeInfoQuery, "-f", "owner="+repo.Owner, "-f", "name="+repo.Name, "-F", "number="+strconv.Itoa(number))...)
	if err != nil {
		return MergeInfo{}, err
	}
	return decodeMergeInfo(out)
}

func (i Issue) wantsListMerge() bool {
	return i.Kind == KindPRs && i.State == "OPEN" && !i.IsDraft && !i.hasMergeConflicts() && i.codexReviewPassed()
}

func addCommentArgs(repo Repository, number int, body string) ([]string, error) {
	if _, err := parseRepository(repo.String()); err != nil {
		return nil, err
	}
	if number <= 0 || strings.TrimSpace(body) == "" {
		return nil, errors.New("Write a comment before posting it.")
	}
	// Pull request conversations use the issue comments endpoint too. A raw
	// field keeps the text literal, whatever characters it starts with.
	return []string{"api", "--hostname", "github.com", "--method", "POST",
		fmt.Sprintf("repos/%s/issues/%d/comments", repo, number), "-f", "body=" + body}, nil
}

func decodeAddedComment(source string) (Comment, error) {
	var r struct {
		NodeID    string   `json:"node_id"`
		Body      string   `json:"body"`
		CreatedAt string   `json:"created_at"`
		User      restUser `json:"user"`
	}
	if err := json.Unmarshal([]byte(source), &r); err != nil {
		return Comment{}, fmt.Errorf("Could not read GitHub’s comment response: %v", err)
	}
	// REST's node_id is the ID that the GraphQL comment pages return.
	if r.NodeID == "" {
		return Comment{}, restMessage(source, "GitHub did not confirm that the comment was posted.")
	}
	return Comment{ID: r.NodeID, Body: r.Body, CreatedAt: r.CreatedAt, Author: r.User.Login, AuthorAvatar: r.User.AvatarURL, AuthorBot: r.User.bot()}, nil
}

// restUser is a comment's author in GitHub's REST responses.
type restUser struct {
	Login     string `json:"login"`
	AvatarURL string `json:"avatar_url"`
	Type      string `json:"type"`
}

func (u restUser) bot() bool { return u.Type == "Bot" }

func addComment(repo Repository, number int, body string) (Comment, error) {
	args, err := addCommentArgs(repo, number, body)
	if err != nil {
		return Comment{}, err
	}
	out, err := runGH(context.Background(), args...)
	if err != nil {
		return Comment{}, err
	}
	return decodeAddedComment(out)
}

func pullRequestDiffArgs(repo Repository, number int) ([]string, error) {
	if _, err := parseRepository(repo.String()); err != nil {
		return nil, err
	}
	if number <= 0 {
		return nil, errors.New("A pull request number is required.")
	}
	return []string{"pr", "diff", strconv.Itoa(number), "--repo", "github.com/" + repo.String(), "--color", "never"}, nil
}

func fetchPullRequestDiff(ctx context.Context, repo Repository, number int) (string, error) {
	args, err := pullRequestDiffArgs(repo, number)
	if err != nil {
		return "", err
	}
	out, err := runGHRaw(ctx, args...)
	if err != nil && (strings.Contains(err.Error(), "too_large") || strings.Contains(err.Error(), "HTTP 406")) {
		// GitHub sends no diff of more than 300 files; its files API pages
		// through up to 3000, each with its patch.
		return fetchPullRequestFiles(ctx, repo, number)
	}
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(out) != "" && !strings.HasPrefix(out, "diff --git ") {
		return "", errors.New("GitHub did not return a unified diff.")
	}
	return out, nil
}

type pullFile struct {
	Filename         string `json:"filename"`
	PreviousFilename string `json:"previous_filename"`
	Status           string `json:"status"`
	Patch            string `json:"patch"`
}

func fetchPullRequestFiles(ctx context.Context, repo Repository, number int) (string, error) {
	// Up to 30 pages of files, so more time than one request gets.
	out, err := runGHRawWithin(ctx, 3*time.Minute, "api", "--paginate", "--jq", ".[]",
		fmt.Sprintf("repos/%s/%s/pulls/%d/files?per_page=100", repo.Owner, repo.Name, number))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.Grow(len(out))
	dec := json.NewDecoder(strings.NewReader(out))
	for dec.More() {
		var f pullFile
		if err := dec.Decode(&f); err != nil {
			return "", fmt.Errorf("GitHub returned unreadable files: %w", err)
		}
		b.WriteString(filePatch(f))
	}
	return b.String(), nil
}

// filePatch writes a file of the files API as git's diff would.
func filePatch(f pullFile) string {
	old, name := f.Filename, f.Filename
	if f.PreviousFilename != "" {
		old = f.PreviousFilename
	}
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n", old, name)
	from, to := "a/"+old, "b/"+name
	switch f.Status {
	case "added":
		b.WriteString("new file mode 100644\n")
		from = "/dev/null"
	case "removed":
		b.WriteString("deleted file mode 100644\n")
		to = "/dev/null"
	case "renamed":
		fmt.Fprintf(&b, "rename from %s\nrename to %s\n", old, name)
	}
	if f.Patch == "" {
		if f.Status != "renamed" {
			fmt.Fprintf(&b, "Binary files %s and %s differ\n", from, to)
		}
		return b.String()
	}
	fmt.Fprintf(&b, "--- %s\n+++ %s\n%s\n", from, to, strings.TrimSuffix(f.Patch, "\n"))
	return b.String()
}

const referenceQuery = `query DiscussionReference($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    issueOrPullRequest(number: $number) { __typename }
  }
}`

func decodeReferenceKind(source string) (ItemKind, error) {
	data, err := decodeGraphQL[struct {
		Repository *struct {
			Item *struct {
				Typename string `json:"__typename"`
			} `json:"issueOrPullRequest"`
		} `json:"repository"`
	}](source)
	if err != nil {
		return 0, err
	}
	if data.Repository != nil && data.Repository.Item != nil {
		switch data.Repository.Item.Typename {
		case "Issue":
			return KindIssues, nil
		case "PullRequest":
			return KindPRs, nil
		}
	}
	return 0, errors.New("Issue or pull request was not found, or your gh account does not have access.")
}

func resolveReference(ctx context.Context, repo Repository, number int) (ItemKind, error) {
	out, err := runGH(ctx, graphqlArgs(referenceQuery, "-f", "owner="+repo.Owner, "-f", "name="+repo.Name, "-F", "number="+strconv.Itoa(number))...)
	if err != nil {
		return 0, err
	}
	return decodeReferenceKind(out)
}

// Active run statuses, listed one server-filtered query each.
var ciActiveStatuses = []string{"in_progress", "queued", "waiting", "pending", "requested"}

const (
	// Cancel POSTs cost 5 secondary-limit points; ~150/min stays under the ~900/min budget.
	ciCancelInterval = 400 * time.Millisecond
	ciPageSize       = 100
	ciMaxPages       = 10
)

func validCIStatus(status string) bool { return slices.Contains(ciActiveStatuses, status) }

func listActiveRunsArgs(repo Repository, status string, page int) ([]string, error) {
	if _, err := parseRepository(repo.String()); err != nil {
		return nil, err
	}
	if !validCIStatus(status) || page < 1 {
		return nil, errors.New("Invalid workflow run query.")
	}
	return []string{"api", fmt.Sprintf("/repos/%s/actions/runs?status=%s&per_page=%d&page=%d&exclude_pull_requests=true", repo, status, ciPageSize, page),
		"-q", ".workflow_runs[].id"}, nil
}

func cancelRunArgs(repo Repository, id int64) ([]string, error) {
	if _, err := parseRepository(repo.String()); err != nil {
		return nil, err
	}
	if id <= 0 {
		return nil, errors.New("Invalid workflow run id.")
	}
	return []string{"api", "-X", "POST", fmt.Sprintf("/repos/%s/actions/runs/%d/cancel", repo, id)}, nil
}

func parseRunIDs(output string) []int64 {
	var ids []int64
	for _, line := range strings.Split(output, "\n") {
		id, err := strconv.ParseInt(strings.TrimSpace(line), 10, 64)
		if err == nil && id > 0 && !strings.ContainsAny(line, "+-") {
			ids = append(ids, id)
		}
	}
	return ids
}

func listActiveRunIDs(repo Repository) ([]int64, error) {
	seen := map[int64]bool{}
	var ids []int64
	for _, status := range ciActiveStatuses {
		for page := 1; page <= ciMaxPages; page++ {
			args, err := listActiveRunsArgs(repo, status, page)
			if err != nil {
				return nil, err
			}
			out, err := runGH(context.Background(), args...)
			if err != nil {
				return nil, err
			}
			found := parseRunIDs(out)
			for _, id := range found {
				if !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
			if len(found) < ciPageSize {
				break
			}
		}
	}
	return ids, nil
}

type StopCIResult struct {
	Cancelled, Already, Failed int
	Err                        string
}

// A 403 is also how GitHub refuses a missing permission, which waiting
// cannot fix.
func isRateLimited(message string) bool {
	return strings.Contains(message, "HTTP 429") || strings.Contains(strings.ToLower(message), "rate limit")
}

func stopAllCI(repo Repository) StopCIResult {
	ids, err := listActiveRunIDs(repo)
	if err != nil {
		return StopCIResult{Err: err.Error()}
	}
	var result StopCIResult
	for i, id := range ids {
		args, err := cancelRunArgs(repo, id)
		if err != nil {
			continue
		}
		_, err = runGH(context.Background(), args...)
		if err != nil && isRateLimited(err.Error()) {
			// Secondary rate limit: wait it out once, as the CLI script does.
			time.Sleep(60 * time.Second)
			_, err = runGH(context.Background(), args...)
		}
		switch {
		case err == nil:
			result.Cancelled++
		case strings.Contains(err.Error(), "HTTP 409"):
			result.Already++
		default:
			result.Failed++
			if result.Err == "" {
				result.Err = err.Error()
			}
			if isRateLimited(err.Error()) || strings.Contains(err.Error(), "HTTP 403") {
				// Still limited, or not allowed: the remaining runs would fail the same way.
				result.Failed += len(ids) - i - 1
				return result
			}
		}
		if i+1 < len(ids) {
			time.Sleep(ciCancelInterval)
		}
	}
	return result
}

func stopCISummary(r StopCIResult) string {
	if r.Err != "" && r.Cancelled+r.Already == 0 {
		return "Could not stop CI runs: " + r.Err
	}
	if r.Cancelled+r.Already+r.Failed == 0 {
		return "No running CI jobs to stop"
	}
	text := fmt.Sprintf("Stopped %d CI run(s)", r.Cancelled)
	if r.Already > 0 {
		text += fmt.Sprintf(" · %d already stopping", r.Already)
	}
	if r.Failed > 0 {
		text += fmt.Sprintf(" · %d failed (%s)", r.Failed, r.Err)
	}
	return text
}

func ciCountArgs(repo Repository, status string) ([]string, error) {
	if _, err := parseRepository(repo.String()); err != nil {
		return nil, err
	}
	if !validCIStatus(status) {
		return nil, errors.New("Invalid workflow run status.")
	}
	return []string{"api", fmt.Sprintf("/repos/%s/actions/runs?status=%s&per_page=1&exclude_pull_requests=true", repo, status), "-q", ".total_count"}, nil
}

func fetchCICounts(ctx context.Context, repo Repository) (inProgress, queued int, err error) {
	counts := [2]int{}
	errs := [2]error{}
	var wg sync.WaitGroup
	for i, status := range []string{"in_progress", "queued"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			args, e := ciCountArgs(repo, status)
			if e != nil {
				errs[i] = e
				return
			}
			out, e := runGH(ctx, args...)
			if e != nil {
				errs[i] = e
				return
			}
			n, e := strconv.Atoi(out)
			if e != nil {
				errs[i] = fmt.Errorf("GitHub returned an unreadable run count: %q", out)
				return
			}
			counts[i] = n
		}()
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return 0, 0, e
		}
	}
	return counts[0], counts[1], nil
}
