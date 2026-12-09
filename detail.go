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

const firstCommentBatch = 10

const issueCommentFields = `id body createdAt url ` + authorFields + ` ` + reactionGroupFields

const issueBodyQuery = `query IssueBody($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    issue(number: $number) {
      number title body url state stateReason createdAt updatedAt
      ` + authorFields + `
      labels(first: 20) { nodes { name color } }
      assignees(first: 20) { nodes { login avatarUrl(size: 80) } }
      milestone { title }
      ` + issuePeopleFields + `
      ` + reactionGroupFields + `
      comments { totalCount }
    }
  }
}`

const issueCommentsQuery = `query IssueComments($owner: String!, $name: String!, $number: Int!, $cursor: String, $first: Int!) {
  repository(owner: $owner, name: $name) {
    issue(number: $number) {
      number
      comments(first: $first, after: $cursor) {
        totalCount
        pageInfo { hasNextPage endCursor }
        nodes { ` + issueCommentFields + ` }
      }
    }
  }
}`

const pullRequestBodyQuery = `query PullRequestBody($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    issue: pullRequest(number: $number) {
      __typename number totalCommentsCount title body url state isDraft mergeable createdAt updatedAt
      baseRefName headRefName headRefOid additions deletions changedFiles
      mergedAt mergedBy { login }
      ` + authorFields + `
      labels(first: 20) { nodes { name color } }
      assignees(first: 20) { nodes { login avatarUrl(size: 80) } }
      milestone { title }
      ` + prPeopleFields + `
      ` + reactionGroupFields + `
      ` + prCheckFields + `
      comments { totalCount }
    }
  }
}`

const reviewCommentFields = `id body createdAt path line originalLine outdated diffHunk url ` + authorFields + ` ` + reactionGroupFields

const pullRequestCommentsQuery = `query PullRequestComments($owner: String!, $name: String!, $number: Int!, $cursor: String, $reviewCursor: String, $first: Int!, $loadComments: Boolean!, $loadReviews: Boolean!) {
  repository(owner: $owner, name: $name) {
    issue: pullRequest(number: $number) {
      __typename number totalCommentsCount
      comments(first: $first, after: $cursor) @include(if: $loadComments) {
        totalCount
        pageInfo { hasNextPage endCursor }
        nodes { ` + issueCommentFields + ` }
      }
      reviews(first: $first, after: $reviewCursor, states: [APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED]) @include(if: $loadReviews) {
        pageInfo { hasNextPage endCursor }
        nodes {
          id body submittedAt state url ` + authorFields + `
          ` + reactionGroupFields + `
          comments(first: 100) {
            pageInfo { hasNextPage endCursor }
            nodes { ` + reviewCommentFields + ` }
          }
        }
      }
    }
  }
}`

const reviewCommentsQuery = `query ReviewComments($review: ID!, $cursor: String!) {
  node(id: $review) {
    ... on PullRequestReview {
      comments(first: 100, after: $cursor) {
        pageInfo { hasNextPage endCursor }
        nodes { ` + reviewCommentFields + ` }
      }
    }
  }
}`

type CommentKind int

const (
	CommentConversation CommentKind = iota
	CommentReview
	CommentInline
)

type Comment struct {
	ID        string
	Body      string
	CreatedAt string
	Author    string
	// AuthorAvatar is the address of the author's picture.
	AuthorAvatar string `json:",omitempty"`
	AuthorBot    bool   `json:",omitempty"`
	Kind         CommentKind
	State        string
	Path         string
	Line         int
	// Outdated marks an inline comment on lines the pull request no longer
	// has; OldSide one on a deleted line, whose Line is the old file's.
	Outdated bool `json:",omitempty"`
	OldSide  bool `json:",omitempty"`
	URL      string
	// Posted is the detail generation when this app added the comment; 0 if fetched.
	Posted    int
	Reactions []ReactionGroup
}

func (c Comment) action(now time.Time) string {
	action := "commented"
	if c.Kind == CommentReview {
		switch c.State {
		case "APPROVED":
			action = "approved"
		case "CHANGES_REQUESTED":
			action = "requested changes"
		case "DISMISSED":
			action = "reviewed (dismissed)"
		default:
			action = "reviewed"
		}
	}
	return action + " " + relativeTime(c.CreatedAt, now)
}

var markdownLabelEscaper = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`)

func (c Comment) displayBody() string {
	body := c.Body
	if strings.TrimSpace(body) == "" {
		body = "This comment has no text."
	}
	if c.Kind != CommentInline || c.Path == "" {
		return body
	}
	location := c.Path
	if c.Line > 0 {
		location += ":" + strconv.Itoa(c.Line)
	}
	label := markdownLabelEscaper.Replace(location)
	context := label
	if c.URL != "" {
		context = "[" + label + "](" + c.URL + ")"
	}
	return "Comment on " + context + "\n\n" + body
}

type ReviewCommentPage struct {
	Review string
	Cursor string
}

type IssueDetail struct {
	Issue    Issue
	Comments []Comment
	HasNext  bool
	Cursor   string
	// SourceCount is the API entries consumed, including reviews without a body.
	SourceCount int
	ReviewPages []ReviewCommentPage
}

type DetailPart int

const (
	PartBody DetailPart = iota
	PartComments
)

type DetailRequest struct {
	Kind   ItemKind
	Repo   Repository
	Number int
	Cursor string
	Append bool
	Limit  int
	read   readToken
}

type DetailResult struct {
	Request      DetailRequest
	Detail       IssueDetail
	Err          string
	Part         DetailPart
	Done         bool
	Cached       bool
	StorageError string
}

// The two connections have unrelated cursors and can finish on different pages.
type prDiscussionCursor struct {
	Comments     string `json:"comments"`
	Reviews      string `json:"reviews"`
	CommentsDone bool   `json:"comments_done"`
	ReviewsDone  bool   `json:"reviews_done"`
}

func parsePRCursor(source string) prDiscussionCursor {
	var c prDiscussionCursor
	if source == "" {
		return c
	}
	if json.Unmarshal([]byte(source), &c) != nil {
		return prDiscussionCursor{Comments: source}
	}
	return c
}

func detailArgs(r DetailRequest, part DetailPart) []string {
	query := issueBodyQuery
	switch {
	case part == PartBody && r.Kind == KindPRs:
		query = pullRequestBodyQuery
	case part == PartComments && r.Kind == KindPRs:
		query = pullRequestCommentsQuery
	case part == PartComments:
		query = issueCommentsQuery
	}
	args := graphqlArgs(query, "-f", "owner="+r.Repo.Owner, "-f", "name="+r.Repo.Name, "-F", "number="+strconv.Itoa(r.Number))
	if part == PartBody {
		return args
	}
	limit := r.Limit
	if limit == 0 {
		limit = pageSize
	}
	args = append(args, "-F", "first="+strconv.Itoa(limit))
	if r.Kind == KindPRs {
		c := parsePRCursor(r.Cursor)
		args = append(args, "-F", "loadComments="+strconv.FormatBool(!c.CommentsDone), "-F", "loadReviews="+strconv.FormatBool(!c.ReviewsDone))
		if c.Comments != "" {
			args = append(args, "-f", "cursor="+c.Comments)
		}
		if c.Reviews != "" {
			args = append(args, "-f", "reviewCursor="+c.Reviews)
		}
	} else if r.Cursor != "" {
		args = append(args, "-f", "cursor="+r.Cursor)
	}
	return args
}

type gqlComment struct {
	ID             string             `json:"id"`
	Body           string             `json:"body"`
	CreatedAt      string             `json:"createdAt"`
	Path           string             `json:"path"`
	Line           int                `json:"line"`
	OriginalLine   int                `json:"originalLine"`
	Outdated       bool               `json:"outdated"`
	DiffHunk       string             `json:"diffHunk"`
	URL            string             `json:"url"`
	Author         *gqlLogin          `json:"author"`
	ReactionGroups []gqlReactionGroup `json:"reactionGroups"`
}

type gqlCommentConnection struct {
	TotalCount int          `json:"totalCount"`
	PageInfo   gqlPageInfo  `json:"pageInfo"`
	Nodes      []gqlComment `json:"nodes"`
}

type gqlReview struct {
	ID             string                `json:"id"`
	Body           string                `json:"body"`
	SubmittedAt    string                `json:"submittedAt"`
	State          string                `json:"state"`
	URL            string                `json:"url"`
	Author         *gqlLogin             `json:"author"`
	ReactionGroups []gqlReactionGroup    `json:"reactionGroups"`
	Comments       *gqlCommentConnection `json:"comments"`
}

type gqlDetail struct {
	gqlIssue
	Comments *gqlCommentConnection `json:"comments"`
	Reviews  *struct {
		PageInfo gqlPageInfo `json:"pageInfo"`
		Nodes    []gqlReview `json:"nodes"`
	} `json:"reviews"`
}

func decodeComments(nodes []gqlComment, kind CommentKind) ([]Comment, error) {
	var out []Comment
	for _, n := range nodes {
		if n.ID == "" {
			return nil, errors.New("GitHub returned a comment without an ID.")
		}
		line := n.Line
		if line <= 0 {
			line = n.OriginalLine
		}
		out = append(out, Comment{ID: n.ID, Body: n.Body, CreatedAt: n.CreatedAt, Author: login(n.Author), AuthorAvatar: avatarURL(n.Author), AuthorBot: isBot(n.Author), Kind: kind,
			Path: n.Path, Line: line, Outdated: n.Outdated || n.Line <= 0, OldSide: endsOnDeletion(n.DiffHunk), URL: n.URL, Reactions: decodeReactionGroups(n.ReactionGroups)})
	}
	return out, nil
}

func decodeDetail(source string, part DetailPart) (IssueDetail, error) {
	data, err := decodeGraphQL[struct {
		Repository *struct {
			Issue *gqlDetail `json:"issue"`
		} `json:"repository"`
	}](source)
	if err != nil {
		return IssueDetail{}, err
	}
	if data.Repository == nil || data.Repository.Issue == nil {
		return IssueDetail{}, errors.New("Issue was not found, or your gh account does not have access.")
	}
	item := data.Repository.Issue
	if item.Number <= 0 {
		return IssueDetail{}, errors.New("GitHub returned an issue without a number.")
	}
	if item.Comments != nil {
		item.gqlIssue.Comments = &gqlCount{TotalCount: item.Comments.TotalCount}
	}
	var issue Issue
	if part == PartComments {
		issue = Issue{Number: item.Number, Comments: item.commentCount()}
		if item.Typename == "PullRequest" {
			issue.Kind = KindPRs
		}
	} else {
		issue, err = item.issue()
		if err != nil {
			return IssueDetail{}, err
		}
		return IssueDetail{Issue: issue}, nil
	}
	if item.Comments == nil && item.Reviews == nil && issue.Kind != KindPRs {
		return IssueDetail{}, errors.New("GitHub’s response did not contain comments.")
	}
	detail := IssueDetail{Issue: issue}
	if item.Comments != nil {
		detail.Comments, err = decodeComments(item.Comments.Nodes, CommentConversation)
		if err != nil {
			return IssueDetail{}, err
		}
		detail.HasNext = item.Comments.PageInfo.HasNextPage
		detail.Cursor = item.Comments.PageInfo.EndCursor
		detail.SourceCount = len(item.Comments.Nodes)
	}
	if issue.Kind != KindPRs {
		return detail, nil
	}
	return decodePRDiscussion(item, detail)
}

func decodePRDiscussion(item *gqlDetail, detail IssueDetail) (IssueDetail, error) {
	comments := slices.Clone(detail.Comments)
	var pages []ReviewCommentPage
	reviewInfo := gqlPageInfo{}
	reviewCount := 0
	if item.Reviews != nil {
		reviewInfo = item.Reviews.PageInfo
		reviewCount = len(item.Reviews.Nodes)
		for _, review := range item.Reviews.Nodes {
			if review.ID == "" {
				return IssueDetail{}, errors.New("GitHub returned a review without an ID.")
			}
			reactions := decodeReactionGroups(review.ReactionGroups)
			// A blank review is a container for inline comments, not a blank card.
			if strings.TrimSpace(review.Body) != "" || len(reactions) > 0 {
				comments = append(comments, Comment{ID: review.ID, Body: review.Body, CreatedAt: review.SubmittedAt, URL: review.URL,
					Author: login(review.Author), AuthorAvatar: avatarURL(review.Author), AuthorBot: isBot(review.Author), Kind: CommentReview, State: review.State, Reactions: reactions})
			}
			if review.Comments == nil {
				return IssueDetail{}, errors.New("GitHub’s response did not contain review comments.")
			}
			inline, err := decodeComments(review.Comments.Nodes, CommentInline)
			if err != nil {
				return IssueDetail{}, err
			}
			comments = mergeComments(comments, inline)
			if review.Comments.PageInfo.HasNextPage {
				if review.Comments.PageInfo.EndCursor == "" {
					return IssueDetail{}, errors.New("GitHub returned review comments without a pagination cursor.")
				}
				pages = append(pages, ReviewCommentPage{Review: review.ID, Cursor: review.Comments.PageInfo.EndCursor})
			}
		}
	}
	cursor := prDiscussionCursor{
		Comments:     detail.Cursor,
		CommentsDone: !detail.HasNext,
		Reviews:      reviewInfo.EndCursor,
		ReviewsDone:  !reviewInfo.HasNextPage,
	}
	encoded, _ := json.Marshal(cursor)
	detail.Comments = sortDiscussion(comments)
	detail.HasNext = !cursor.CommentsDone || !cursor.ReviewsDone
	detail.Cursor = string(encoded)
	detail.SourceCount += reviewCount
	detail.ReviewPages = pages
	return detail, nil
}

// reviewPageFetches bounds the reviews whose further comments load at once.
const reviewPageFetches = 4

func fetchReviewComments(ctx context.Context, detail IssueDetail) (IssueDetail, error) {
	pages := make([][]Comment, len(detail.ReviewPages))
	errs := make([]error, len(detail.ReviewPages))
	slots := make(chan struct{}, reviewPageFetches)
	var wg sync.WaitGroup
	for i, page := range detail.ReviewPages {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			pages[i], errs[i] = fetchReviewPage(ctx, page)
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return IssueDetail{}, err
		}
	}
	comments := slices.Clone(detail.Comments)
	for _, inline := range pages {
		comments = mergeComments(comments, inline)
	}
	detail.Comments = sortDiscussion(comments)
	detail.ReviewPages = nil
	return detail, nil
}

// fetchReviewPage loads the inline comments of a review past its first page.
func fetchReviewPage(ctx context.Context, page ReviewCommentPage) ([]Comment, error) {
	var comments []Comment
	for {
		out, err := runGH(ctx, graphqlArgs(reviewCommentsQuery, "-f", "review="+page.Review, "-f", "cursor="+page.Cursor)...)
		if err != nil {
			return nil, err
		}
		data, err := decodeGraphQL[struct {
			Node *struct {
				Comments *gqlCommentConnection `json:"comments"`
			} `json:"node"`
		}](out)
		if err != nil {
			return nil, err
		}
		if data.Node == nil || data.Node.Comments == nil {
			return nil, errors.New("GitHub’s response did not contain review comments.")
		}
		inline, err := decodeComments(data.Node.Comments.Nodes, CommentInline)
		if err != nil {
			return nil, err
		}
		comments = append(comments, inline...)
		info := data.Node.Comments.PageInfo
		if !info.HasNextPage {
			return comments, nil
		}
		if info.EndCursor == "" || info.EndCursor == page.Cursor {
			return nil, errors.New("GitHub’s review comment pagination did not advance.")
		}
		page.Cursor = info.EndCursor
	}
}

func sortDiscussion(source []Comment) []Comment {
	comments := slices.Clone(source)
	slices.SortStableFunc(comments, func(a, b Comment) int {
		if c := strings.Compare(a.CreatedAt, b.CreatedAt); c != 0 {
			return c
		}
		// Put a review summary before inline comments submitted at the same instant.
		if (a.Kind == CommentReview) != (b.Kind == CommentReview) {
			if a.Kind == CommentReview {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return comments
}

func mergeComments(first, second []Comment) []Comment {
	comments := slices.Clone(first)
	seen := map[string]bool{}
	for _, c := range comments {
		seen[c.ID] = true
	}
	for _, c := range second {
		if !seen[c.ID] {
			comments = append(comments, c)
			seen[c.ID] = true
		}
	}
	return comments
}

func fetchDetailPart(r DetailRequest, part DetailPart) (IssueDetail, error) {
	out, err := runGH(r.read.ctx, detailArgs(r, part)...)
	if err != nil {
		return IssueDetail{}, err
	}
	detail, err := decodeDetail(out, part)
	if err != nil {
		return IssueDetail{}, err
	}
	if r.Kind == KindPRs && part == PartComments {
		return fetchReviewComments(r.read.ctx, detail)
	}
	return detail, nil
}

// Description and first replies can arrive in either order. Pagination never
// holds up the description, and loading more replies doesn't re-fetch it.
func fetchDetail(r DetailRequest, emit func(DetailResult)) {
	var body sync.WaitGroup
	if !r.Append {
		if issue, ok := readIssueBody(r); ok && !cancelled(r.read.ctx) {
			emit(DetailResult{Request: r, Part: PartBody, Detail: IssueDetail{Issue: issue}, Cached: true, Done: true})
		}
		if discussion, ok := readDiscussion(r); ok && !cancelled(r.read.ctx) {
			emit(DetailResult{Request: r, Part: PartComments, Detail: discussion, Cached: true})
		}
		body.Go(func() { fetchBody(r, emit) })
	}
	fetchCommentPages(r, emit)
	body.Wait()
}

func fetchBody(r DetailRequest, emit func(DetailResult)) {
	started := time.Now()
	detail, err := fetchDetailPart(r, PartBody)
	if err != nil {
		if !cancelled(r.read.ctx) {
			emit(DetailResult{Request: r, Part: PartBody, Err: err.Error(), Done: true})
		}
		return
	}
	if cancelled(r.read.ctx) {
		return
	}
	profile("issue description", started)
	storageError := ""
	if err := storeIssueBody(r, detail.Issue); err != nil {
		storageError = err.Error()
	}
	emit(DetailResult{Request: r, Part: PartBody, Detail: detail, StorageError: storageError, Done: true})
}

func fetchCommentPages(r DetailRequest, emit func(DetailResult)) {
	cursor := r.Cursor
	remaining := pageSize
	var loaded IssueDetail
	for remaining > 0 {
		if cancelled(r.read.ctx) {
			return
		}
		limit := firstCommentBatch
		if remaining != pageSize {
			// Everything after the first replies comes in one request.
			limit = remaining
		}
		batch := r
		batch.Cursor, batch.Limit = cursor, limit
		started := time.Now()
		page, err := fetchDetailPart(batch, PartComments)
		if err != nil {
			if !cancelled(r.read.ctx) {
				emit(DetailResult{Request: r, Part: PartComments, Err: err.Error(), Done: true})
			}
			return
		}
		if cancelled(r.read.ctx) {
			return
		}
		profile(fmt.Sprintf("comments (%d)", len(page.Comments)), started)
		comments := mergeComments(loaded.Comments, page.Comments)
		loaded = page
		loaded.Comments = comments
		remaining -= page.SourceCount
		done := remaining <= 0 || !page.HasNext || page.SourceCount == 0 || page.Cursor == cursor
		storageError := ""
		if done && !r.Append {
			if err := storeDiscussion(r, loaded); err != nil {
				storageError = err.Error()
			}
		}
		emit(DetailResult{Request: r, Part: PartComments, Detail: loaded, StorageError: storageError, Done: done})
		if done {
			return
		}
		cursor = page.Cursor
	}
}

// endsOnDeletion tells whether the hunk GitHub quotes above an inline
// comment ends on a deleted line, which the comment is then on.
func endsOnDeletion(hunk string) bool {
	hunk = strings.TrimRight(hunk, "\n")
	last := hunk[strings.LastIndexByte(hunk, '\n')+1:]
	return strings.HasPrefix(last, "-")
}
