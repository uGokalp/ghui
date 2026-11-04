package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const ghTimeout = 30 * time.Second

var errCancelled = errors.New("Request cancelled.")

var foundGH sync.Map

// findGH remembers where gh was found, but not that it was missing, so
// installing it and refreshing works without a restart.
func findGH() (string, error) {
	if path, ok := foundGH.Load("gh"); ok {
		return path.(string), nil
	}
	path, err := lookUpGH()
	if err == nil {
		foundGH.Store("gh", path)
	}
	return path, err
}

func lookUpGH() (string, error) {
	if path, err := exec.LookPath("gh"); err == nil {
		return path, nil
	}
	// Apps opened from Finder inherit a minimal PATH without Homebrew.
	for _, path := range []string{"/opt/homebrew/bin/gh", "/usr/local/bin/gh", "/home/linuxbrew/.linuxbrew/bin/gh"} {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	return "", errors.New("GitHub CLI was not found. Install gh and run gh auth login, then refresh.")
}

func runGH(ctx context.Context, args ...string) (string, error) {
	out, err := runGHRaw(ctx, args...)
	return strings.TrimSpace(out), err
}

// Arguments go directly to gh, without shell interpolation. Diff content
// keeps its whitespace, so callers that need it use runGHRaw.
func runGHRaw(ctx context.Context, args ...string) (string, error) {
	return runGHRawWithin(ctx, ghTimeout, args...)
}

func runGHRawWithin(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return "", errCancelled
	}
	gh, err := findGH()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	env := ghEnvironment()
	out, err := runGHCommand(ctx, gh, args, env)
	if err == nil {
		return out, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		// gh moved since it was found: look again next time.
		foundGH.Delete("gh")
	}
	direct, ok := ghProxyRetryEnvironment(env, err.Error())
	if !ok {
		return "", err
	}
	// A refused proxy connection never reached GitHub, so retrying cannot
	// repeat a mutation. Keep the same cancellation and time budget.
	out, err = runGHCommand(ctx, gh, args, direct)
	if err != nil {
		return "", fmt.Errorf("The local proxy is unavailable. A direct GitHub connection also failed: %v", err)
	}
	return out, nil
}

// runGHCommand runs gh; tests replace it.
var runGHCommand = runGHProcess

func runGHProcess(ctx context.Context, gh string, args []string, env map[string]string) (string, error) {
	cmd := exec.CommandContext(ctx, gh, args...)
	cmd.Env = environList(env)
	// A child of gh that keeps stdout open must not hold up a killed call.
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return "", errors.New("GitHub took too long to respond. Try refreshing again.")
		case ctx.Err() != nil:
			return "", errCancelled
		}
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("GitHub CLI is no longer at %s. Refresh to look for it again: %w", gh, err)
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", errors.New(msg)
		}
		if msg := strings.TrimSpace(stdout.String()); msg != "" {
			return "", errors.New(msg)
		}
		return "", fmt.Errorf("gh failed: %v", err)
	}
	return stdout.String(), nil
}

var ghEnvironment = sync.OnceValue(func() map[string]string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	env["GH_PROMPT_DISABLED"] = "1"
	env["GH_NO_UPDATE_NOTIFIER"] = "1"
	env["NO_COLOR"] = "1"
	return env
})

func environList(env map[string]string) []string {
	list := make([]string, 0, len(env))
	for k, v := range env {
		list = append(list, k+"="+v)
	}
	return list
}

var ghProxyVariables = []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"}

// Only bypass a configured loopback proxy after its TCP connection was
// refused. Authentication, API errors, timeouts and remote proxy failures
// must not retry.
func ghProxyRetryEnvironment(env map[string]string, message string) (map[string]string, bool) {
	const prefix = "proxyconnect tcp: dial tcp "
	const suffix = ": connect: connection refused"
	at := strings.Index(message, prefix)
	if at < 0 || !strings.HasSuffix(message, suffix) {
		return nil, false
	}
	endpoint, err := url.Parse("http://" + strings.TrimSuffix(message[at+len(prefix):], suffix))
	if err != nil || !ghLoopbackHost(endpoint.Hostname()) {
		return nil, false
	}
	// gh's HTTPS transport prefers the uppercase variable when both are set.
	value := env["HTTPS_PROXY"]
	if value == "" {
		value = env["https_proxy"]
	}
	if value == "" {
		return nil, false
	}
	if !strings.Contains(value, "://") {
		value = "http://" + value
	}
	proxy, err := url.Parse(value)
	if err != nil {
		return nil, false
	}
	host := strings.ToLower(proxy.Hostname())
	if (proxy.Scheme != "http" && proxy.Scheme != "https") || !ghLoopbackHost(host) {
		return nil, false
	}
	port := proxy.Port()
	if port == "" {
		port = "80"
		if proxy.Scheme == "https" {
			port = "443"
		}
	}
	if port != endpoint.Port() || (host != "localhost" && host != endpoint.Hostname()) {
		return nil, false
	}
	direct := maps.Clone(env)
	for _, name := range ghProxyVariables {
		delete(direct, name)
	}
	return direct, true
}

func ghLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func graphqlArgs(query string, fields ...string) []string {
	args := []string{"api", "--hostname", "github.com", "graphql", "-f", "query=" + query}
	for i := 0; i+1 < len(fields); i += 2 {
		args = append(args, fields[i], fields[i+1])
	}
	return args
}

type gqlError struct {
	Message string `json:"message"`
}

func decodeGraphQL[T any](source string) (T, error) {
	var response struct {
		Data   T          `json:"data"`
		Errors []gqlError `json:"errors"`
	}
	if err := json.Unmarshal([]byte(source), &response); err != nil {
		var zero T
		return zero, fmt.Errorf("Could not read GitHub’s response: %v", err)
	}
	if len(response.Errors) > 0 {
		messages := make([]string, len(response.Errors))
		for i, e := range response.Errors {
			messages[i] = e.Message
		}
		return response.Data, errors.New(strings.Join(messages, "\n"))
	}
	return response.Data, nil
}

func profile(kind string, started time.Time) {
	if os.Getenv("GHGUI_PROFILE") == "1" {
		fmt.Fprintf(os.Stderr, "%s ready in %dms\n", kind, time.Since(started).Milliseconds())
	}
}

func noCache() bool { return os.Getenv("GHGUI_NO_CACHE") == "1" }
