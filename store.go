package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS issues (
  key TEXT PRIMARY KEY, repository TEXT, number INTEGER, title TEXT, state TEXT,
  created_at TEXT, updated_at TEXT, metadata TEXT, body TEXT, body_loaded INTEGER, listed INTEGER);
CREATE TABLE IF NOT EXISTS repositories (key TEXT PRIMARY KEY, open_count INTEGER, closed_count INTEGER);
CREATE TABLE IF NOT EXISTS issue_pages (
  key TEXT PRIMARY KEY, repository TEXT, state TEXT, cursor TEXT, has_next INTEGER,
  oldest_created TEXT, oldest_number INTEGER);
CREATE TABLE IF NOT EXISTS chatgpt_reviews (key TEXT PRIMARY KEY, pr_url TEXT, conversation_url TEXT);
CREATE TABLE IF NOT EXISTS recent_repositories (key TEXT PRIMARY KEY, name TEXT, opened INTEGER);
CREATE TABLE IF NOT EXISTS window_tabs (position INTEGER PRIMARY KEY, name TEXT, kind TEXT, active INTEGER);
CREATE TABLE IF NOT EXISTS favorite_repositories (position INTEGER PRIMARY KEY, name TEXT);
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE IF NOT EXISTS guides (key TEXT PRIMARY KEY, guide TEXT, written INTEGER);
CREATE TABLE IF NOT EXISTS discussions (key TEXT PRIMARY KEY, comments TEXT, cursor TEXT, has_next INTEGER, count INTEGER);
CREATE TABLE IF NOT EXISTS diffs (key TEXT PRIMARY KEY, head TEXT, diff TEXT);
CREATE INDEX IF NOT EXISTS issues_created ON issues(repository, state, listed, created_at);
CREATE INDEX IF NOT EXISTS issues_updated ON issues(repository, state, listed, updated_at);`

var (
	dbOnce sync.Once
	dbConn *sqlite.DB
	dbErr  error
	// Writes are read-modify-write; one at a time keeps them consistent.
	dbWrite sync.Mutex
)

func issueDatabasePath() string {
	if path := os.Getenv("GHGUI_DB_PATH"); path != "" {
		return path
	}
	if dir := os.Getenv("GHGUI_CACHE_DIR"); dir != "" {
		return filepath.Join(dir, "ghui.sqlite3")
	}
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "ghui", "ghui.sqlite3")
	}
	root := os.Getenv("XDG_DATA_HOME")
	if root == "" {
		root = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(root, "ghui", "ghui.sqlite3")
}

func database() (*sqlite.DB, error) {
	dbOnce.Do(func() {
		path := issueDatabasePath()
		if dbErr = os.MkdirAll(filepath.Dir(path), 0o700); dbErr != nil {
			return
		}
		ctx := context.Background()
		db, err := sqlite.Open(ctx, path, sqlite.OpenOptions{BusyTimeout: 1500 * time.Millisecond})
		if err != nil {
			dbErr = err
			return
		}
		_ = os.Chmod(path, 0o600)
		for _, stmt := range []string{"PRAGMA journal_mode = WAL", "PRAGMA synchronous = NORMAL"} {
			if _, err := db.Query(ctx, stmt); err != nil {
				dbErr = err
				db.Close()
				return
			}
		}
		schema := make([]sqlite.Statement, 0, 16)
		for _, stmt := range splitStatements(schemaSQL) {
			schema = append(schema, sqlite.Statement{SQL: stmt})
		}
		if _, err := db.Transaction(ctx, schema); err != nil {
			dbErr = err
			db.Close()
			return
		}
		dbConn = db
	})
	return dbConn, dbErr
}

func splitStatements(s string) []string {
	var out []string
	for _, stmt := range strings.Split(s, ";") {
		if stmt = strings.TrimSpace(stmt); stmt != "" {
			out = append(out, stmt)
		}
	}
	return out
}

func itoa(n int) string { return strconv.Itoa(n) }

// Keep issue rows intact while giving PRs independent counts, cursors and
// listings in the same tables.
func storageRepository(repo Repository, kind ItemKind) string {
	if kind == KindPRs {
		return repo.lower() + ":prs"
	}
	return repo.lower()
}

type storedIssue struct {
	key, repository, title, state, createdAt, updatedAt, metadata, body string
	number                                                              int
	bodyLoaded, listed                                                  bool
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func num(v any) int {
	n, _ := v.(int64)
	return int(n)
}

func boolean(v any) bool { return num(v) != 0 }

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func loadStoredIssue(ctx context.Context, db *sqlite.DB, key string) (*storedIssue, error) {
	found, err := loadStoredIssues(ctx, db, []string{key})
	if err != nil {
		return nil, err
	}
	return found[key], nil
}

// loadStoredIssues reads every row named by keys in one query.
func loadStoredIssues(ctx context.Context, db *sqlite.DB, keys []string) (map[string]*storedIssue, error) {
	found := make(map[string]*storedIssue, len(keys))
	if len(keys) == 0 {
		return found, nil
	}
	var b strings.Builder
	b.Grow(len(storedIssueColumns) + len(keys)*2 + 24)
	b.WriteString(`SELECT `)
	b.WriteString(storedIssueColumns)
	b.WriteString(` FROM issues WHERE key IN (`)
	args := make([]any, len(keys))
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('?')
		args[i] = k
	}
	b.WriteByte(')')
	rows, err := db.Query(ctx, b.String(), args...)
	if err != nil {
		return nil, err
	}
	for _, v := range rows.Values {
		s := storedIssue{key: str(v[0]), repository: str(v[1]), number: num(v[2]), title: str(v[3]), state: str(v[4]),
			createdAt: str(v[5]), updatedAt: str(v[6]), metadata: str(v[7]), body: str(v[8]), bodyLoaded: boolean(v[9]), listed: boolean(v[10])}
		found[s.key] = &s
	}
	return found, nil
}

const storedIssueColumns = `key, repository, number, title, state, created_at, updated_at, metadata, body, body_loaded, listed`

const issueInsertSQL = `INSERT OR REPLACE INTO issues (key, repository, number, title, state, created_at, updated_at, metadata, body, body_loaded, listed)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

func decodeStoredIssue(metadata string) (Issue, error) {
	var issue Issue
	err := json.Unmarshal([]byte(metadata), &issue)
	return issue, err
}

// mergedRecord is the row issue should write, keeping newer metadata a
// slower response must not revert and a body already stored.
func mergedRecord(repo Repository, issue Issue, bodyLoaded bool, previous *storedIssue) storedIssue {
	repository := storageRepository(repo, issue.Kind)
	meta := issue
	meta.Body = ""
	encoded, _ := json.Marshal(meta)
	record := storedIssue{key: repository + "#" + itoa(issue.Number), repository: repository, number: issue.Number, title: issue.Title, state: issue.listState(),
		createdAt: issue.CreatedAt, updatedAt: issue.updatedAt(), metadata: string(encoded), body: issue.Body, bodyLoaded: bodyLoaded, listed: true}
	if previous == nil {
		return record
	}
	old := *previous
	oldIssue, _ := decodeStoredIssue(old.metadata)
	wasMerged := issue.Kind == KindPRs && oldIssue.State == "MERGED"
	staleOpen := old.state == "CLOSED" && issue.State == "OPEN" && old.updatedAt == record.updatedAt
	staleDraft := issue.Kind == KindPRs && !oldIssue.IsDraft && issue.IsDraft && old.updatedAt == record.updatedAt
	if (old.updatedAt > record.updatedAt && issue.State != "MERGED") || (wasMerged && issue.State != "MERGED") || staleOpen || staleDraft {
		// A slower response must not revert newer metadata from another
		// worker. Merged PRs cannot reopen; a confirmed closure beats an
		// OPEN read from the same second; a stale draft read must not undo
		// marking a PR ready.
		record = old
		record.listed = true
	} else if !bodyLoaded {
		record.body, record.bodyLoaded = old.body, old.bodyLoaded
	}
	if bodyLoaded && (old.updatedAt <= issue.updatedAt() || !old.bodyLoaded) {
		record.body, record.bodyLoaded = issue.Body, true
	}
	return record
}

func (s storedIssue) statement() sqlite.Statement {
	return sqlite.Statement{SQL: issueInsertSQL, Args: []any{s.key, s.repository, s.number, s.title, s.state,
		s.createdAt, s.updatedAt, s.metadata, s.body, b2i(s.bodyLoaded), b2i(s.listed)}}
}

// writeStatements runs stmts as one transaction, one writer at a time, so a
// group of changes lands together in a single commit.
func writeStatements(stmts []sqlite.Statement) error {
	if len(stmts) == 0 {
		return nil
	}
	db, err := database()
	if err != nil {
		return err
	}
	dbWrite.Lock()
	defer dbWrite.Unlock()
	_, err = db.Transaction(context.Background(), stmts)
	return err
}

func savePage(ctx context.Context, db *sqlite.DB, r FetchRequest, page IssuePage, complete bool) error {
	repository := storageRepository(r.Repo, r.Kind)
	keys := make([]string, len(page.Issues))
	for i, issue := range page.Issues {
		keys[i] = repository + "#" + itoa(issue.Number)
	}
	existing, err := loadStoredIssues(ctx, db, keys)
	if err != nil {
		return err
	}
	stmts := make([]sqlite.Statement, 0, len(page.Issues)+3)
	stmts = append(stmts, sqlite.Statement{SQL: `INSERT OR REPLACE INTO repositories (key, open_count, closed_count) VALUES (?, ?, ?)`,
		Args: []any{repository, page.OpenCount, page.ClosedCount}})
	if complete && !r.Append {
		// Hide missing rows only in the range covered by a successful refresh.
		// Older pages and downloaded descriptions remain available.
		if !page.HasNext {
			stmts = append(stmts, sqlite.Statement{SQL: `UPDATE issues SET listed = 0 WHERE repository = ? AND state = ?`, Args: []any{repository, r.State}})
		} else if len(page.Issues) > 0 {
			last := page.Issues[len(page.Issues)-1]
			stmts = append(stmts, sqlite.Statement{SQL: `UPDATE issues SET listed = 0 WHERE repository = ? AND state = ? AND (created_at > ? OR (created_at = ? AND number >= ?))`,
				Args: []any{repository, r.State, last.CreatedAt, last.CreatedAt, last.Number}})
		}
	}
	for i, issue := range page.Issues {
		stmts = append(stmts, mergedRecord(r.Repo, issue, false, existing[keys[i]]).statement())
	}
	key := repository + ":" + r.State
	var last Issue
	if len(page.Issues) > 0 {
		last = page.Issues[len(page.Issues)-1]
	}
	cursor, hasNext, oldestCreated, oldestNumber := page.Cursor, page.HasNext, last.CreatedAt, last.Number
	if !r.Append && page.HasNext {
		rows, err := db.Query(ctx, `SELECT cursor, oldest_created, oldest_number FROM issue_pages WHERE key = ?`, key)
		if err != nil {
			return err
		}
		if len(rows.Values) > 0 {
			v := rows.Values[0]
			if str(v[1]) < oldestCreated || (str(v[1]) == oldestCreated && num(v[2]) < oldestNumber) {
				// Refresh the top without losing the pagination position of older data.
				cursor, oldestCreated, oldestNumber = str(v[0]), str(v[1]), num(v[2])
			}
		}
	}
	stmts = append(stmts, sqlite.Statement{SQL: `INSERT OR REPLACE INTO issue_pages (key, repository, state, cursor, has_next, oldest_created, oldest_number) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		Args: []any{key, repository, r.State, cursor, b2i(hasNext), oldestCreated, oldestNumber}})
	_, err = db.Transaction(ctx, stmts)
	return err
}

func issuePage(ctx context.Context, db *sqlite.DB, r FetchRequest) (IssuePage, error) {
	repository := storageRepository(r.Repo, r.Kind)
	stats, err := db.Query(ctx, `SELECT open_count, closed_count FROM repositories WHERE key = ?`, repository)
	if err != nil || len(stats.Values) == 0 {
		return IssuePage{}, err
	}
	rows, err := db.Query(ctx, `SELECT metadata FROM issues WHERE repository = ? AND state = ? AND listed = 1 ORDER BY created_at DESC`, repository, r.State)
	if err != nil {
		return IssuePage{}, err
	}
	var issues []Issue
	for _, v := range rows.Values {
		issue, err := decodeStoredIssue(str(v[0]))
		if err != nil {
			return IssuePage{}, err
		}
		issues = append(issues, issue)
	}
	page := IssuePage{Issues: sortIssues(issues, r.Sort), OpenCount: num(stats.Values[0][0]), ClosedCount: num(stats.Values[0][1])}
	pages, err := db.Query(ctx, `SELECT cursor, has_next FROM issue_pages WHERE key = ?`, repository+":"+r.State)
	if err != nil {
		return IssuePage{}, err
	}
	if len(pages.Values) > 0 {
		page.Cursor, page.HasNext = str(pages.Values[0][0]), boolean(pages.Values[0][1])
	}
	return page, nil
}

func readIssueCache(r FetchRequest) (IssuePage, bool) {
	if noCache() {
		return IssuePage{}, false
	}
	db, err := database()
	if err != nil {
		return IssuePage{}, false
	}
	page, err := issuePage(context.Background(), db, r)
	if err != nil || (len(page.Issues) == 0 && page.OpenCount == 0 && page.ClosedCount == 0) {
		return IssuePage{}, false
	}
	return page, true
}

func storeIssuePage(r FetchRequest, page IssuePage, complete bool) (IssuePage, error) {
	if noCache() || cancelled(r.read.ctx) {
		return page, nil
	}
	db, err := database()
	if err != nil {
		return IssuePage{}, err
	}
	dbWrite.Lock()
	defer dbWrite.Unlock()
	ctx := context.Background()
	if err := savePage(ctx, db, r, page, complete); err != nil {
		return IssuePage{}, err
	}
	return issuePage(ctx, db, r)
}

func storeIssueBody(r DetailRequest, issue Issue) error {
	if noCache() || cancelled(r.read.ctx) {
		return nil
	}
	return writeIssue(r.Repo, issue, true)
}

// writeIssue stores issue, keeping metadata a newer write already stored.
func writeIssue(repo Repository, issue Issue, bodyLoaded bool) error {
	db, err := database()
	if err != nil {
		return err
	}
	dbWrite.Lock()
	defer dbWrite.Unlock()
	ctx := context.Background()
	previous, err := loadStoredIssue(ctx, db, storageRepository(repo, issue.Kind)+"#"+itoa(issue.Number))
	if err != nil {
		return err
	}
	_, err = db.Transaction(ctx, []sqlite.Statement{mergedRecord(repo, issue, bodyLoaded, previous).statement()})
	return err
}

func readIssueBody(r DetailRequest) (Issue, bool) {
	if noCache() {
		return Issue{}, false
	}
	db, err := database()
	if err != nil {
		return Issue{}, false
	}
	stored, err := loadStoredIssue(context.Background(), db, storageRepository(r.Repo, r.Kind)+"#"+itoa(r.Number))
	if err != nil || stored == nil || !stored.bodyLoaded {
		return Issue{}, false
	}
	issue, err := decodeStoredIssue(stored.metadata)
	if err != nil {
		return Issue{}, false
	}
	issue.Body = stored.body
	return issue, true
}

func storeClosedItem(repo Repository, issue Issue) error {
	if noCache() {
		return nil
	}
	db, err := database()
	if err != nil {
		return err
	}
	dbWrite.Lock()
	defer dbWrite.Unlock()
	ctx := context.Background()
	repository := storageRepository(repo, issue.Kind)
	previous, err := loadStoredIssue(ctx, db, repository+"#"+itoa(issue.Number))
	if err != nil {
		return err
	}
	stmts := []sqlite.Statement{mergedRecord(repo, issue, true, previous).statement()}
	if previous != nil && previous.state == "OPEN" {
		stmts = append(stmts, sqlite.Statement{SQL: `UPDATE repositories SET open_count = MAX(0, open_count - 1), closed_count = closed_count + 1 WHERE key = ?`,
			Args: []any{repository}})
	}
	_, err = db.Transaction(ctx, stmts)
	return err
}

type ChatgptReview struct {
	Key             string
	PRURL           string
	ConversationURL string
}

// storeGuide keeps a pull request's guide, by guideKey, for ghui guide's
// and the app's next look.
func storeGuide(key string, g *guide) error {
	data, err := json.Marshal(g)
	if err != nil {
		return err
	}
	return writeStatements([]sqlite.Statement{{SQL: `INSERT OR REPLACE INTO guides (key, guide, written) VALUES (?, ?, ?)`,
		Args: []any{key, string(data), time.Now().UnixMilli()}}})
}

func readGuide(key string) (*guide, error) {
	db, err := database()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(context.Background(), `SELECT guide FROM guides WHERE key = ?`, key)
	if err != nil || len(rows.Values) == 0 {
		return nil, err
	}
	var g guide
	if err := json.Unmarshal([]byte(str(rows.Values[0][0])), &g); err != nil {
		return nil, err
	}
	return &g, nil
}

// guideKey names a pull request's guide at a head commit.
func guideKey(repo Repository, number int, head string) string {
	return repo.lower() + "#" + itoa(number) + "@" + head
}

func discussionKey(r DetailRequest) string {
	return storageRepository(r.Repo, r.Kind) + "#" + itoa(r.Number)
}

// storeDiscussion keeps a discussion's comments, so opening it again shows
// them at once while a fresh read replaces them.
func storeDiscussion(r DetailRequest, d IssueDetail) error {
	if noCache() || cancelled(r.read.ctx) {
		return nil
	}
	data, err := json.Marshal(d.Comments)
	if err != nil {
		return err
	}
	return writeStatements([]sqlite.Statement{{
		SQL:  `INSERT OR REPLACE INTO discussions (key, comments, cursor, has_next, count) VALUES (?, ?, ?, ?, ?)`,
		Args: []any{discussionKey(r), string(data), d.Cursor, b2i(d.HasNext), d.Issue.Comments},
	}})
}

func readDiscussion(r DetailRequest) (IssueDetail, bool) {
	if noCache() {
		return IssueDetail{}, false
	}
	db, err := database()
	if err != nil {
		return IssueDetail{}, false
	}
	rows, err := db.Query(context.Background(), `SELECT comments, cursor, has_next, count FROM discussions WHERE key = ?`, discussionKey(r))
	if err != nil || len(rows.Values) == 0 {
		return IssueDetail{}, false
	}
	var comments []Comment
	if json.Unmarshal([]byte(str(rows.Values[0][0])), &comments) != nil {
		return IssueDetail{}, false
	}
	return IssueDetail{Issue: Issue{Number: r.Number, Kind: r.Kind, Comments: num(rows.Values[0][3])},
		Comments: comments, Cursor: str(rows.Values[0][1]), HasNext: boolean(rows.Values[0][2])}, true
}

// diffCacheLimit bounds the diff text kept per pull request.
const diffCacheLimit = 4 << 20

func diffCacheKey(repo Repository, number int) string {
	return storageRepository(repo, KindPRs) + "#" + itoa(number)
}

// storeDiffCache keeps a pull request's diff at head, so its files show at
// once the next time that commit is opened.
func storeDiffCache(repo Repository, number int, head, text string) error {
	if noCache() || head == "" || text == "" || len(text) > diffCacheLimit {
		return nil
	}
	return writeStatements([]sqlite.Statement{{
		SQL:  `INSERT OR REPLACE INTO diffs (key, head, diff) VALUES (?, ?, ?)`,
		Args: []any{diffCacheKey(repo, number), head, text},
	}})
}

// readDiffCache returns the diff stored for head, and nothing for another commit.
func readDiffCache(repo Repository, number int, head string) (string, bool) {
	if noCache() || head == "" {
		return "", false
	}
	db, err := database()
	if err != nil {
		return "", false
	}
	rows, err := db.Query(context.Background(), `SELECT head, diff FROM diffs WHERE key = ?`, diffCacheKey(repo, number))
	if err != nil || len(rows.Values) == 0 || str(rows.Values[0][0]) != head {
		return "", false
	}
	return str(rows.Values[0][1]), true
}
