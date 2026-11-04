package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

const (
	chatgptConversationPrefix      = "https://chatgpt.com/c/"
	chatgptLocalConversationPrefix = "https://chatgpt.com/c/local-chatgpt"
)

func chatgptPrompt(target string) string {
	return "Review PR " + target + ". Ignore CI, Leave comment."
}

// The prompt parameter fills the composer without sending. Spaces are %20
// so they cannot appear as literal plus signs in the composer.
func chatgptReviewURL(target string) string {
	return "https://chatgpt.com/?prompt=" + strings.ReplaceAll(url.QueryEscape(chatgptPrompt(target)), "+", "%20")
}

// Also find chats opened by the original q-based review action.
func chatgptPrefillURLs(target string) []string {
	return []string{chatgptReviewURL(target), "https://chatgpt.com/?q=" + url.QueryEscape(chatgptPrompt(target)) + "&submit=false"}
}

func resolveChatgptReview(review ChatgptReview, historyPaths []string) ChatgptReview {
	if review.ConversationURL != "" {
		return review
	}
	if conversation, ok := firefoxChatgptConversation(historyPaths, chatgptPrefillURLs(review.PRURL)); ok {
		review.ConversationURL = conversation
	}
	return review
}

func runChatgptReview(review ChatgptReview) (ChatgptReview, string, string) {
	resolved := resolveChatgptReview(review, firefoxHistoryPaths())
	storageError := ""
	if err := storeChatgptReview(resolved); err != nil {
		storageError = err.Error()
	}
	target := resolved.ConversationURL
	if target == "" {
		target = chatgptReviewURL(resolved.PRURL)
	}
	launchError := ""
	if err := openInFirefox(target); err != nil {
		launchError = err.Error()
	}
	return resolved, launchError, storageError
}

func firefoxHistoryPaths() []string {
	home, _ := os.UserHomeDir()
	root := filepath.Join(home, ".mozilla", "firefox")
	switch runtime.GOOS {
	case "darwin":
		root = filepath.Join(home, "Library", "Application Support", "Firefox", "Profiles")
	case "windows":
		root = filepath.Join(os.Getenv("APPDATA"), "Mozilla", "Firefox", "Profiles")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	type firefoxProfile struct {
		path    string
		written time.Time
	}
	var profiles []firefoxProfile
	for _, e := range entries {
		path := filepath.Join(root, e.Name(), "places.sqlite")
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			profiles = append(profiles, firefoxProfile{path, lastWrite(path)})
		}
	}
	slices.SortFunc(profiles, func(a, b firefoxProfile) int { return b.written.Compare(a.written) })
	paths := make([]string, len(profiles))
	for i, p := range profiles {
		paths[i] = p.path
	}
	return paths
}

func lastWrite(path string) time.Time {
	var latest time.Time
	for _, p := range []string{path, path + "-wal"} {
		if info, err := os.Stat(p); err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Query a private snapshot, including uncheckpointed visits, so the running
// browser's history is never modified.
func firefoxChatgptConversation(historyPaths, prefillURLs []string) (string, bool) {
	for _, history := range historyPaths {
		dir, err := os.MkdirTemp("", "ghui-firefox-history-")
		if err != nil {
			continue
		}
		snapshot := filepath.Join(dir, "places.sqlite")
		if copyFile(history, snapshot) != nil {
			os.RemoveAll(dir)
			continue
		}
		for _, suffix := range []string{"-wal", "-journal"} {
			if _, err := os.Stat(history + suffix); err == nil {
				copyFile(history+suffix, snapshot+suffix)
			}
		}
		found, ok := chatgptConversationFromHistory(snapshot, prefillURLs)
		os.RemoveAll(dir)
		if ok {
			return found, true
		}
	}
	return "", false
}

// Require the temporary local-chatgpt visit before the server conversation.
// Opening an older chat from the sidebar must not assign an unrelated review.
func chatgptConversationFromHistory(historyPath string, prefillURLs []string) (string, bool) {
	if len(prefillURLs) == 0 {
		return "", false
	}
	if info, err := os.Stat(historyPath); err != nil || info.IsDir() {
		return "", false
	}
	ctx := context.Background()
	db, err := sqlite.Open(ctx, historyPath, sqlite.OpenOptions{})
	if err != nil {
		return "", false
	}
	defer db.Close()
	placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(prefillURLs)), ", ")
	query := fmt.Sprintf(`with recursive site(id, parent, url, visited) as (
		select v.id, v.from_visit, p.url, v.visit_date
		from moz_places p join moz_historyvisits v on v.place_id = p.id
		where p.url like 'https://chatgpt.com/%%'
	), chain(id, depth, url) as (
		select id, 0, url from site where url in (%s)
		union all
		select s.id, c.depth + 1, s.url from chain c join site s on s.parent = c.id
		where c.depth < 4 and c.url not like '%s%%'
	)
	select s.url from chain c join site s on s.parent = c.id
	where c.url like '%s%%' and s.url like '%s%%' and s.url not like '%s%%'
	order by s.visited desc limit 1`, placeholders, chatgptConversationPrefix, chatgptLocalConversationPrefix, chatgptConversationPrefix, chatgptLocalConversationPrefix)
	args := make([]any, len(prefillURLs))
	for i, u := range prefillURLs {
		args[i] = u
	}
	rows, err := db.Query(ctx, query, args...)
	if err != nil || len(rows.Values) == 0 || len(rows.Values[0]) == 0 {
		return "", false
	}
	return chatgptConversationURL(str(rows.Values[0][0]))
}

func chatgptConversationURL(raw string) (string, bool) {
	if !strings.HasPrefix(raw, chatgptConversationPrefix) || strings.HasPrefix(raw, chatgptLocalConversationPrefix) {
		return "", false
	}
	id := raw[len(chatgptConversationPrefix):]
	for _, sep := range []string{"?", "#", "/"} {
		id, _, _ = strings.Cut(id, sep)
	}
	if id == "" {
		return "", false
	}
	return chatgptConversationPrefix + id, true
}

func openInFirefox(target string) error {
	// Pass the URL directly as an argument so prompt text cannot become shell code.
	if runtime.GOOS == "darwin" {
		if err := exec.Command("open", "-a", "Firefox", target).Run(); err != nil {
			return errors.New("Could not open ChatGPT in Firefox. Make sure Firefox is installed.")
		}
		return nil
	}
	cmd := exec.Command("firefox", "--new-tab", target)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("Could not start Firefox: %v", err)
	}
	// A newly launched Firefox may stay alive until the user closes it.
	go cmd.Wait()
	return nil
}
