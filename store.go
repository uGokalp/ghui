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

const schema = `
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
		for _, stmt := range splitStatements(schema) {
			if _, err := db.Execute(ctx, stmt); err != nil {
				dbErr = err
				db.Close()
				return
			}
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
	rows, err := db.Query(ctx, `SELECT key, repository, number, title, state, created_at, updated_at, metadata, body, body_loaded, listed FROM issues WHERE key = ?`, key)
	if err != nil || len(rows.Values) == 0 {
		return nil, err
	}
	v := rows.Values[0]
	return &storedIssue{key: str(v[0]), repository: str(v[1]), number: num(v[2]), title: str(v[3]), state: str(v[4]),
		createdAt: str(v[5]), updatedAt: str(v[6]), metadata: str(v[7]), body: str(v[8]), bodyLoaded: boolean(v[9]), listed: boolean(v[10])}, nil
}

func decodeStoredIssue(metadata string) (Issue, error) {
	var issue Issue
	err := json.Unmarshal([]byte(metadata), &issue)
	return issue, err
}

func saveIssue(ctx context.Context, db *sqlite.DB, repo Repository, issue Issue, bodyLoaded bool) error {
	repository := storageRepository(repo, issue.Kind)
	key := repository + "#" + itoa(issue.Number)
	previous, err := loadStoredIssue(ctx, db, key)
	if err != nil {
		return err
	}
	meta := issue
	meta.Body = ""
	encoded, _ := json.Marshal(meta)
	record := storedIssue{key: key, repository: repository, number: issue.Number, title: issue.Title, state: issue.listState(),
		createdAt: issue.CreatedAt, updatedAt: issue.updatedAt(), metadata: string(encoded), body: issue.Body, bodyLoaded: bodyLoaded, listed: true}
	if previous != nil {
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
	}
	_, err = db.Execute(ctx, `INSERT OR REPLACE INTO issues (key, repository, number, title, state, created_at, updated_at, metadata, body, body_loaded, listed)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, record.key, record.repository, record.number, record.title, record.state,
		record.createdAt, record.updatedAt, record.metadata, record.body, b2i(record.bodyLoaded), b2i(record.listed))
	return err
}

// withTransaction runs fn on the shared connection, one writer at a time.
// MyGo's SQLite refuses SAVEPOINT, so fn runs without a transaction there.
func withTransaction(fn func(ctx context.Context, db *sqlite.DB) error) error {
	db, err := database()
	if err != nil {
		return err
	}
	dbWrite.Lock()
	defer dbWrite.Unlock()
	ctx := context.Background()
	if _, err := db.Execute(ctx, "SAVEPOINT ghui"); err != nil {
		return fn(ctx, db)
	}
	if err := fn(ctx, db); err != nil {
		db.Execute(ctx, "ROLLBACK TO ghui")
		db.Execute(ctx, "RELEASE ghui")
		return err
	}
	_, err = db.Execute(ctx, "RELEASE ghui")
	return err
}

func savePage(ctx context.Context, db *sqlite.DB, r FetchRequest, page IssuePage, complete bool) error {
	repository := storageRepository(r.Repo, r.Kind)
	if _, err := db.Execute(ctx, `INSERT OR REPLACE INTO repositories (key, open_count, closed_count) VALUES (?, ?, ?)`,
		repository, page.OpenCount, page.ClosedCount); err != nil {
		return err
	}
	if complete && !r.Append {
		// Hide missing rows only in the range covered by a successful refresh.
		// Older pages and downloaded descriptions remain available.
		if !page.HasNext {
			if _, err := db.Execute(ctx, `UPDATE issues SET listed = 0 WHERE repository = ? AND state = ?`, repository, r.State); err != nil {
				return err
			}
		} else if len(page.Issues) > 0 {
			last := page.Issues[len(page.Issues)-1]
			if _, err := db.Execute(ctx, `UPDATE issues SET listed = 0 WHERE repository = ? AND state = ? AND (created_at > ? OR (created_at = ? AND number >= ?))`,
				repository, r.State, last.CreatedAt, last.CreatedAt, last.Number); err != nil {
				return err
			}
		}
	}
	for _, issue := range page.Issues {
		if err := saveIssue(ctx, db, r.Repo, issue, false); err != nil {
			return err
		}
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
	_, err := db.Execute(ctx, `INSERT OR REPLACE INTO issue_pages (key, repository, state, cursor, has_next, oldest_created, oldest_number) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		key, repository, r.State, cursor, b2i(hasNext), oldestCreated, oldestNumber)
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
	if err := withTransaction(func(ctx context.Context, db *sqlite.DB) error { return savePage(ctx, db, r, page, complete) }); err != nil {
		return IssuePage{}, err
	}
	db, _ := database()
	return issuePage(context.Background(), db, r)
}

func storeIssueBody(r DetailRequest, issue Issue) error {
	if noCache() || cancelled(r.read.ctx) {
		return nil
	}
	return withTransaction(func(ctx context.Context, db *sqlite.DB) error { return saveIssue(ctx, db, r.Repo, issue, true) })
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
	return withTransaction(func(ctx context.Context, db *sqlite.DB) error {
		repository := storageRepository(repo, issue.Kind)
		previous, err := loadStoredIssue(ctx, db, repository+"#"+itoa(issue.Number))
		if err != nil {
			return err
		}
		if err := saveIssue(ctx, db, repo, issue, true); err != nil {
			return err
		}
		if previous != nil && previous.state == "OPEN" {
			_, err = db.Execute(ctx, `UPDATE repositories SET open_count = MAX(0, open_count - 1), closed_count = closed_count + 1 WHERE key = ?`, repository)
		}
		return err
	})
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
	return withTransaction(func(ctx context.Context, db *sqlite.DB) error {
		_, err := db.Execute(ctx, `INSERT OR REPLACE INTO guides (key, guide, written) VALUES (?, ?, ?)`, key, string(data), time.Now().UnixMilli())
		return err
	})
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
