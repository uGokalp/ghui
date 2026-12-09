package main

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Keep nested PR review queries bounded and tooltips readable.
const reactionGroupFields = `reactionGroups { content viewerHasReacted reactors(first: 10) { totalCount nodes { ... on User { login } ... on Bot { login } ... on Organization { login } ... on Mannequin { login } } } }`

// prListFields are what a pull request's row shows beyond an issue's:
// who opened it, its review, the issues it closes and its last commit's CI.
const prListFields = `authorAssociation reviewDecision
        closingIssuesReferences { totalCount }
        commits(last: 1) { nodes { commit { statusCheckRollup { state } } } }`

// prCheckFields add the checks of the last commit, for its page.
const prCheckFields = `authorAssociation reviewDecision
      closingIssuesReferences { totalCount }
      commits(last: 1) { nodes { commit { statusCheckRollup { state contexts(first: 100) { nodes {
        __typename
        ... on CheckRun { name status conclusion detailsUrl checkSuite { workflowRun { workflow { name } } } }
        ... on StatusContext { context state targetUrl }
      } } } } } }`

var reactionContents = []string{"THUMBS_UP", "THUMBS_DOWN", "LAUGH", "HOORAY", "CONFUSED", "HEART", "ROCKET", "EYES"}

const issuesQuery = `query Issues($owner: String!, $name: String!, $state: IssueState!, $cursor: String, $first: Int!) {
  repository(owner: $owner, name: $name) {
    open: issues(states: OPEN) { totalCount }
    closed: issues(states: CLOSED) { totalCount }
    issues(first: $first, after: $cursor, states: [$state], orderBy: {field: CREATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes {
        number title url state stateReason createdAt updatedAt
        author { login }
        labels(first: 20) { nodes { name color } }
        assignees(first: 20) { nodes { login } }
        milestone { title }
        ` + reactionGroupFields + `
        comments { totalCount }
      }
    }
  }
}`

const pullRequestsQuery = `query PullRequests($owner: String!, $name: String!, $states: [PullRequestState!]!, $cursor: String, $first: Int!) {
  repository(owner: $owner, name: $name) {
    open: pullRequests(states: OPEN) { totalCount }
    closed: pullRequests(states: [CLOSED, MERGED]) { totalCount }
    issues: pullRequests(first: $first, after: $cursor, states: $states, orderBy: {field: CREATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes {
        __typename number title url state isDraft mergeable createdAt updatedAt totalCommentsCount
        baseRefName headRefName headRefOid additions deletions changedFiles
        mergedAt mergedBy { login }
        author { login }
        labels(first: 20) { nodes { name color } }
        assignees(first: 20) { nodes { login } }
        milestone { title }
        ` + reactionGroupFields + `
        ` + prListFields + `
        comments { totalCount }
      }
    }
  }
}`

type gqlLogin struct {
	Login     string `json:"login"`
	AvatarURL string `json:"avatarUrl"`
	Typename  string `json:"__typename"`
}

// authorFields asks an author's picture and kind, which a discussion's
// cards show.
const authorFields = `author { login avatarUrl(size: 80) __typename }`

type gqlReactionGroup struct {
	Content          string `json:"content"`
	ViewerHasReacted bool   `json:"viewerHasReacted"`
	Reactors         struct {
		TotalCount int        `json:"totalCount"`
		Nodes      []gqlLogin `json:"nodes"`
	} `json:"reactors"`
}

type gqlCount struct {
	TotalCount int `json:"totalCount"`
}

type gqlPageInfo struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}

type gqlIssue struct {
	Typename           string    `json:"__typename"`
	Number             int       `json:"number"`
	Title              string    `json:"title"`
	Body               string    `json:"body"`
	URL                string    `json:"url"`
	State              string    `json:"state"`
	StateReason        string    `json:"stateReason"`
	IsDraft            bool      `json:"isDraft"`
	Mergeable          string    `json:"mergeable"`
	CreatedAt          string    `json:"createdAt"`
	UpdatedAt          string    `json:"updatedAt"`
	TotalCommentsCount *int      `json:"totalCommentsCount"`
	BaseRefName        string    `json:"baseRefName"`
	HeadRefName        string    `json:"headRefName"`
	HeadRefOid         string    `json:"headRefOid"`
	Additions          int       `json:"additions"`
	Deletions          int       `json:"deletions"`
	ChangedFiles       int       `json:"changedFiles"`
	MergedAt           string    `json:"mergedAt"`
	MergedBy           *gqlLogin `json:"mergedBy"`
	Author             *gqlLogin `json:"author"`
	Labels             struct {
		Nodes []struct {
			Name  string `json:"name"`
			Color string `json:"color"`
		} `json:"nodes"`
	} `json:"labels"`
	Assignees struct {
		Nodes []gqlLogin `json:"nodes"`
	} `json:"assignees"`
	Milestone      *struct{ Title string } `json:"milestone"`
	ReactionGroups []gqlReactionGroup      `json:"reactionGroups"`
	Comments       *gqlCount               `json:"comments"`
	AuthorAssoc    string                  `json:"authorAssociation"`
	ReviewDecision string                  `json:"reviewDecision"`
	ClosingIssues  *gqlCount               `json:"closingIssuesReferences"`
	gqlPeople
	Commits *struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					State    string `json:"state"`
					Contexts struct {
						Nodes []gqlCheck `json:"nodes"`
					} `json:"contexts"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
}

type gqlCheck struct {
	Typename   string `json:"__typename"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	DetailsURL string `json:"detailsUrl"`
	Context    string `json:"context"`
	State      string `json:"state"`
	TargetURL  string `json:"targetUrl"`
	CheckSuite *struct {
		WorkflowRun *struct {
			Workflow struct {
				Name string `json:"name"`
			} `json:"workflow"`
		} `json:"workflowRun"`
	} `json:"checkSuite"`
}

// check is a check run or a commit status, as one state: SUCCESS,
// FAILURE, PENDING, or NEUTRAL for what passed without a verdict.
func (g gqlCheck) check() Check {
	if g.Typename == "StatusContext" {
		state := g.State
		if state == "ERROR" {
			state = "FAILURE"
		}
		if state == "EXPECTED" {
			state = "PENDING"
		}
		return Check{Name: g.Context, State: state, URL: g.TargetURL}
	}
	c := Check{Name: g.Name, URL: g.DetailsURL}
	if g.CheckSuite != nil && g.CheckSuite.WorkflowRun != nil {
		c.Workflow = g.CheckSuite.WorkflowRun.Workflow.Name
	}
	switch {
	case g.Status != "COMPLETED":
		c.State = "PENDING"
	case g.Conclusion == "SUCCESS":
		c.State = "SUCCESS"
	case g.Conclusion == "FAILURE" || g.Conclusion == "TIMED_OUT" || g.Conclusion == "STARTUP_FAILURE" || g.Conclusion == "ACTION_REQUIRED":
		c.State = "FAILURE"
	case g.Conclusion == "CANCELLED":
		c.State = "CANCELLED"
	default:
		c.State = "NEUTRAL"
	}
	return c
}

func login(l *gqlLogin) string {
	if l == nil {
		return ""
	}
	return l.Login
}

func avatarURL(l *gqlLogin) string {
	if l == nil {
		return ""
	}
	return l.AvatarURL
}

func isBot(l *gqlLogin) bool { return l != nil && l.Typename == "Bot" }

func decodeReactionGroups(groups []gqlReactionGroup) []ReactionGroup {
	var out []ReactionGroup
	for _, g := range groups {
		known := false
		for _, c := range reactionContents {
			known = known || c == g.Content
		}
		if !known || g.Reactors.TotalCount <= 0 {
			continue
		}
		seen := map[string]bool{}
		var users []string
		for _, n := range g.Reactors.Nodes {
			key := strings.ToLower(n.Login)
			if n.Login == "" || seen[key] {
				continue
			}
			seen[key] = true
			users = append(users, n.Login)
		}
		out = append(out, ReactionGroup{Content: g.Content, Total: g.Reactors.TotalCount, Users: users, ViewerHasReacted: g.ViewerHasReacted})
	}
	return out
}

// PR comments.totalCount excludes review summaries and inline comments.
func (n gqlIssue) commentCount() int {
	if n.TotalCommentsCount != nil {
		return *n.TotalCommentsCount
	}
	if n.Comments != nil {
		return n.Comments.TotalCount
	}
	return 0
}

func (n gqlIssue) issue() (Issue, error) {
	if n.Number <= 0 || n.Title == "" {
		return Issue{}, errors.New("GitHub returned an issue without a number or title.")
	}
	issue := Issue{
		Number: n.Number, Title: n.Title, Body: n.Body, URL: n.URL, State: n.State, StateReason: n.StateReason,
		CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt, Author: login(n.Author), Comments: n.commentCount(),
		Reactions: decodeReactionGroups(n.ReactionGroups), IsDraft: n.IsDraft, Mergeable: n.Mergeable,
		BaseRef: n.BaseRefName, HeadRef: n.HeadRefName, HeadOID: n.HeadRefOid, MergedAt: n.MergedAt,
		AuthorAvatar: avatarURL(n.Author), AuthorBot: isBot(n.Author),
		MergedBy: login(n.MergedBy), Additions: n.Additions, Deletions: n.Deletions, ChangedFiles: n.ChangedFiles,
	}
	if n.Typename == "PullRequest" {
		issue.Kind = KindPRs
	}
	for _, l := range n.Labels.Nodes {
		issue.Labels = append(issue.Labels, Label{Name: l.Name, Color: l.Color})
	}
	for _, a := range n.Assignees.Nodes {
		issue.Assignees = append(issue.Assignees, a.Login)
	}
	if n.Milestone != nil {
		issue.Milestone = n.Milestone.Title
	}
	n.people(&issue)
	issue.AuthorAssociation, issue.ReviewDecision = n.AuthorAssoc, n.ReviewDecision
	if n.ClosingIssues != nil {
		issue.LinkedIssues = n.ClosingIssues.TotalCount
	}
	if n.Commits != nil && len(n.Commits.Nodes) > 0 {
		if r := n.Commits.Nodes[0].Commit.StatusCheckRollup; r != nil {
			issue.CIState = r.State
			issue.Checks = make([]Check, 0, len(r.Contexts.Nodes))
			for _, g := range r.Contexts.Nodes {
				issue.Checks = append(issue.Checks, g.check())
			}
			slices.SortStableFunc(issue.Checks, compareChecks)
		}
	}
	return issue, nil
}

type FetchRequest struct {
	Kind           ItemKind
	Repo           Repository
	State          string
	Sort           string
	Cursor         string
	Append         bool
	Limit          int
	UseCache       bool
	RefreshThrough Issue
	read           readToken
}

type FetchResult struct {
	Request      FetchRequest
	Page         IssuePage
	Err          string
	Done         bool
	Cached       bool
	Stored       bool
	StorageError string
}

func listArgs(r FetchRequest, query string) []string {
	if query == "" {
		query = issuesQuery
		if r.Kind == KindPRs {
			query = pullRequestsQuery
		}
	}
	limit := r.Limit
	if limit == 0 {
		limit = pageSize
	}
	state := "state=" + r.State
	if r.Kind == KindPRs {
		state = "states[]=" + r.State
	}
	// The server order is fixed so local sorting never invalidates a cursor.
	args := graphqlArgs(query, "-f", "owner="+r.Repo.Owner, "-f", "name="+r.Repo.Name, "-f", state, "-F", "first="+strconv.Itoa(limit))
	if r.Kind == KindPRs && r.State == "CLOSED" {
		args = append(args, "-f", "states[]=MERGED")
	}
	if r.Cursor != "" {
		args = append(args, "-f", "cursor="+r.Cursor)
	}
	return args
}

func recentClosedPRArgs(r FetchRequest) []string {
	r.Cursor = ""
	r.Limit = pageSize
	return listArgs(r, strings.Replace(pullRequestsQuery, "field: CREATED_AT", "field: UPDATED_AT", 1))
}

func decodePage(source string) (IssuePage, error) {
	data, err := decodeGraphQL[struct {
		Repository *struct {
			Open   *gqlCount `json:"open"`
			Closed *gqlCount `json:"closed"`
			Issues *struct {
				PageInfo gqlPageInfo `json:"pageInfo"`
				Nodes    []gqlIssue  `json:"nodes"`
			} `json:"issues"`
		} `json:"repository"`
	}](source)
	if err != nil {
		return IssuePage{}, err
	}
	repo := data.Repository
	if repo == nil {
		return IssuePage{}, errors.New("Repository was not found, or your gh account does not have access.")
	}
	if repo.Issues == nil || repo.Open == nil || repo.Closed == nil {
		return IssuePage{}, errors.New("GitHub’s response did not contain issue data.")
	}
	page := IssuePage{OpenCount: repo.Open.TotalCount, ClosedCount: repo.Closed.TotalCount,
		HasNext: repo.Issues.PageInfo.HasNextPage, Cursor: repo.Issues.PageInfo.EndCursor}
	for _, node := range repo.Issues.Nodes {
		issue, err := node.issue()
		if err != nil {
			return IssuePage{}, err
		}
		page.Issues = append(page.Issues, issue)
	}
	return page, nil
}

func fetchIssues(r FetchRequest) (IssuePage, error) {
	out, err := runGH(r.read.ctx, listArgs(r, "")...)
	if err != nil {
		return IssuePage{}, err
	}
	return decodePage(out)
}

func cancelled(ctx context.Context) bool { return ctx != nil && ctx.Err() != nil }

func fetchList(r FetchRequest, emit func(FetchResult)) {
	refreshThrough := r.RefreshThrough
	if !r.Append {
		started := time.Now()
		if cached, ok := readIssueCache(r); ok {
			if cancelled(r.read.ctx) {
				return
			}
			for _, issue := range cached.Issues {
				if refreshThrough.Number == 0 || compareOldest(issue, refreshThrough) < 0 {
					refreshThrough = issue
				}
			}
			if r.UseCache {
				profile("cached issues ("+strconv.Itoa(len(cached.Issues))+")", started)
				emit(FetchResult{Request: r, Page: cached, Cached: true})
			}
		}
	}
	fail := func(err error) {
		if !cancelled(r.read.ctx) {
			emit(FetchResult{Request: r, Err: err.Error(), Done: true})
		}
	}
	// Keep creation-order cursors for Load more, but include recently active
	// closed PRs that may have been created long before the loaded pages.
	// They load alongside the batches, and the last waits for them, so they
	// join the list once, as it completes.
	var recent []Issue
	var recentErr error
	var recentRead sync.WaitGroup
	defer recentRead.Wait()
	recentArrived := make(chan struct{})
	if r.Kind == KindPRs && r.State == "CLOSED" && !r.Append {
		recentRead.Go(func() {
			defer close(recentArrived)
			out, err := runGH(r.read.ctx, recentClosedPRArgs(r)...)
			if err == nil {
				var page IssuePage
				page, err = decodePage(out)
				recent = page.Issues
			}
			recentErr = err
		})
	} else {
		close(recentArrived)
	}
	// show reports false, with the recent read's error if it failed, once
	// the list should stop.
	show := func(loaded IssuePage, latest []Issue, done bool) (bool, error) {
		// Earlier batches are stored already; the last one stores every row,
		// as hiding rows missing from the refresh needs the whole range.
		toStore := loaded
		if !done && !noCache() {
			toStore.Issues = latest
		}
		storageError := ""
		stored, err := storeIssuePage(r, toStore, done)
		if err != nil {
			storageError = err.Error()
			stored = loaded
		}
		if cancelled(r.read.ctx) {
			return false, nil
		}
		if done {
			recentRead.Wait()
		}
		var arrived []Issue
		select {
		case <-recentArrived:
			if recentErr != nil {
				return false, recentErr
			}
			arrived = recent
		default:
		}
		canonical := numbersOf(stored.Issues)
		shown := stored
		shown.Issues = mergeRecentPRs(stored.Issues, arrived)
		shown.Supplemental = filterIssues(arrived, func(i Issue) bool { return !canonical[i.Number] })
		emit(FetchResult{Request: r, Page: shown, Done: done, Stored: storageError == "" && !noCache(), StorageError: storageError})
		return true, nil
	}

	// A short first batch loads beside the whole page and shows if it comes
	// first, so the page costs one round trip rather than two in turn.
	var showing sync.Mutex
	pageArrived := false
	var preview sync.WaitGroup
	defer preview.Wait()
	previewCtx, stopPreview := context.WithCancel(contextOf(r.read.ctx))
	defer stopPreview()
	preview.Go(func() {
		batch := r
		batch.Limit, batch.read.ctx = firstIssueBatch, previewCtx
		page, err := fetchIssues(batch)
		if err != nil {
			return
		}
		showing.Lock()
		defer showing.Unlock()
		if !pageArrived && !cancelled(previewCtx) {
			show(page, page.Issues, false)
		}
	})
	settle := func() {
		showing.Lock()
		pageArrived = true
		stopPreview()
	}

	cursor := r.Cursor
	var loaded IssuePage
	remaining := pageSize
	for {
		if cancelled(r.read.ctx) {
			return
		}
		batch := r
		batch.Cursor, batch.Limit = cursor, remaining
		if remaining <= 0 {
			batch.Limit = pageSize
		}
		started := time.Now()
		page, err := fetchIssues(batch)
		settle()
		if err != nil {
			showing.Unlock()
			fail(err)
			return
		}
		if cancelled(r.read.ctx) {
			showing.Unlock()
			return
		}
		profile("issues ("+strconv.Itoa(len(page.Issues))+")", started)
		issues := mergeIssues(loaded.Issues, page.Issues)
		loaded = page
		loaded.Issues = issues
		remaining -= len(page.Issues)
		// Revalidate every loaded row, including older pages kept in SQLite.
		// Otherwise a PR merged beyond the first page can remain open forever.
		var last Issue
		if len(page.Issues) > 0 {
			last = page.Issues[len(page.Issues)-1]
		}
		refreshed := refreshThrough.Number == 0 || compareOldest(last, refreshThrough) <= 0
		done := (remaining <= 0 && refreshed) || !page.HasNext || len(page.Issues) == 0 || page.Cursor == cursor
		ok, err := show(loaded, page.Issues, done)
		showing.Unlock()
		if !ok {
			if err != nil {
				fail(err)
			}
			return
		}
		if done {
			return
		}
		cursor = page.Cursor
	}
}

func contextOf(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
