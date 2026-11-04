package main

import "slices"

// writeOp tracks one kind of write to GitHub: only one runs at a time, and
// its errors are kept per issue or PR.
type writeOp struct {
	loading    bool
	generation int
	number     int
	errors     map[int]string
}

func newWriteOp() writeOp { return writeOp{errors: map[int]string{}} }

func (o *writeOp) begin(number int) int {
	o.generation++
	o.loading = true
	o.number = number
	delete(o.errors, number)
	return o.generation
}

// finish reports whether the result belongs to the write in progress.
func (o *writeOp) finish(generation, number int, err error) bool {
	if !o.loading || generation != o.generation || number != o.number {
		return false
	}
	o.loading = false
	if err != nil {
		o.errors[number] = err.Error()
		return false
	}
	delete(o.errors, number)
	return true
}

func (o *writeOp) reset() {
	o.generation++
	o.loading = false
	clear(o.errors)
}

// startWrite runs write for issue in the background, one per op at a time.
// Once GitHub has it, patch updates every copy of the item, given each copy
// and the write's result. failed runs if GitHub refused the write.
func (a *App) startWrite(op *writeOp, issue Issue, write func(Repository, Issue) (Issue, string, error), patch func(copy, result Issue) Issue, failed func()) {
	repo := a.repo
	generation := op.begin(issue.Number)
	a.spawn(func() {
		result, storageError, err := write(repo, issue)
		a.post(func() {
			if repo != a.repo {
				return
			}
			if !op.finish(generation, issue.Number, err) {
				if err != nil && failed != nil {
					failed()
				}
				return
			}
			if storageError != "" {
				a.storageError = storageError
			}
			a.landWrite(issue, func(copy Issue) Issue { return patch(copy, result) })
		})
	})
}

// landWrite applies a write GitHub has taken to every copy of the item,
// moving it between the Open and Closed lists if its state changed, and
// stops the reads begun before it so they cannot restore the old item.
func (a *App) landWrite(before Issue, patch func(Issue) Issue) {
	number, kind := before.Number, before.Kind
	a.reads.prefetch.cancel()
	latest := before
	if a.kind == kind {
		if i := slices.IndexFunc(a.issues, func(i Issue) bool { return i.Number == number }); i >= 0 {
			latest = a.issues[i]
		}
	}
	if cached, ok := a.detailCache[number]; ok && cached.Detail.Issue.Kind == kind {
		latest = cached.Detail.Issue
		cached.Detail.Issue = patch(latest)
		a.detailCache[number] = cached
	}
	after := patch(latest)
	moved := before.listState() != after.listState()
	for _, state := range []string{"OPEN", "CLOSED"} {
		key := kind.key() + "_" + state
		if page, ok := a.listCache[key]; ok {
			a.listCache[key] = landedPage(page, after, patch, state, moved, a.sort)
		}
	}
	if a.kind != kind {
		return
	}
	a.reads.list.cancel()
	a.loading = false
	page := landedPage(IssuePage{Issues: a.issues, OpenCount: a.openCount, ClosedCount: a.closedCount}, after, patch, a.state, moved, a.sort)
	a.issues, a.openCount, a.closedCount = page.Issues, page.OpenCount, page.ClosedCount
	if !slices.ContainsFunc(a.issues, func(i Issue) bool { return i.Number == number }) {
		delete(a.selected, number)
	}
	if a.activeIssue == number {
		a.stopDetail()
		a.detail.Issue = patch(a.detail.Issue)
	}
	a.startFetch(false)
	if a.activeIssue == number {
		a.startDetailFetch(false)
	}
}

// landedPage patches the item in a page listing state: it stays if it still
// has that state, and joins the page it moved to.
func landedPage(page IssuePage, item Issue, patch func(Issue) Issue, state string, moved bool, sort string) IssuePage {
	found := false
	issues := make([]Issue, 0, len(page.Issues)+1)
	for _, i := range page.Issues {
		if i.Number != item.Number {
			issues = append(issues, i)
			continue
		}
		found = true
		if patched := patch(i); patched.listState() == state {
			issues = append(issues, patched)
		}
	}
	if !found && moved && item.listState() == state {
		issues = append(issues, item)
	}
	if moved && item.listState() == "CLOSED" {
		page.OpenCount, page.ClosedCount = max(0, page.OpenCount-1), page.ClosedCount+1
	} else if moved {
		page.OpenCount, page.ClosedCount = page.OpenCount+1, max(0, page.ClosedCount-1)
	}
	page.Issues = sortIssues(issues, sort)
	return page
}

// startClose closes the open issue or PR on GitHub.
func (a *App) startClose() {
	op, can := &a.closeOp, a.canCloseIssue()
	if a.kind == KindPRs {
		op, can = &a.closePROp, a.canClosePR()
	}
	if can {
		a.startWrite(op, a.detail.Issue, closeItem, issueWithClosure, nil)
	}
}

func issueWithClosure(issue, closed Issue) Issue {
	// Keep replies and metadata that may have changed while the write was running.
	issue.State, issue.StateReason, issue.UpdatedAt = closed.State, closed.StateReason, closed.UpdatedAt
	issue.MergedAt = closed.MergedAt
	return issue
}

func (a *App) startSquashMerge(issue Issue) {
	a.startWrite(&a.mergeOp, issue, squashMerge, issueWithClosure, func() {
		// The head may have moved; look the PR up again before offering a retry.
		delete(a.mergeInfos, issue.Number)
		delete(a.mergeInfoFailed, issue.Number)
	})
}

func (a *App) startMarkReady() {
	if a.canMarkReady() {
		a.startWrite(&a.readyOp, a.detail.Issue, markReady, issueMarkedReady, nil)
	}
}

func issueMarkedReady(issue, ready Issue) Issue {
	// Preserve metadata and replies that changed while the request was running.
	issue.IsDraft = false
	if ready.UpdatedAt > issue.UpdatedAt {
		issue.UpdatedAt = ready.UpdatedAt
	}
	return issue
}

func (a *App) startAddComment() {
	if !a.canAddComment() {
		return
	}
	repo, kind, number, body := a.repo, a.kind, a.activeIssue, a.commentDraft()
	generation := a.commentOp.begin(number)
	a.commentKind, a.commentBody = kind, body
	a.spawn(func() {
		comment, err := addComment(repo, number, body)
		a.post(func() {
			if repo != a.repo || !a.commentOp.finish(generation, number, err) {
				return
			}
			a.applyComment(kind, number, body, comment)
		})
	})
}

func detailWithComment(detail IssueDetail, comment Comment) IssueDetail {
	detail.Issue.Comments++
	detail.Comments = mergeComments(detail.Comments, []Comment{comment})
	return detail
}

func (a *App) applyComment(kind ItemKind, number int, body string, comment Comment) {
	if a.drafts()[number] == body {
		delete(a.drafts(), number)
	}
	a.landComment(kind, number, comment)
}

// landComment adds a comment GitHub has taken to every copy of its item.
func (a *App) landComment(kind ItemKind, number int, comment Comment) {
	// Reads that began before now may not include the comment yet.
	comment.Posted = a.reads.detail.generation
	a.reads.prefetch.cancel()
	if cached, ok := a.detailCache[number]; ok && cached.Detail.Issue.Kind == kind {
		cached.Detail = detailWithComment(cached.Detail, comment)
		a.detailCache[number] = cached
	}
	if a.kind != kind {
		return
	}
	if i := slices.IndexFunc(a.issues, func(issue Issue) bool { return issue.Number == number }); i >= 0 {
		a.issues = slices.Clone(a.issues)
		a.issues[i].Comments++
	}
	if a.activeIssue == number {
		a.detail = detailWithComment(a.detail, comment)
	}
}
