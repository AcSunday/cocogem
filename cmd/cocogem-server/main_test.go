package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/app/engine"
)

func TestRemovedModesCannotStartOrCreateData(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "server")
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build server: %s: %v", output, err)
	}
	for _, argument := range []string{"--demo", "--demo-pace=0"} {
		t.Run(argument, func(t *testing.T) {
			data := filepath.Join(dir, "unexpected-data")
			command := exec.CommandContext(t.Context(), binary, argument)
			command.Env = append(os.Environ(), "COCOGEM_DATA_DIR="+data)
			output, err := command.CombinedOutput()
			if err == nil || !strings.Contains(string(output), "flag provided but not defined") {
				t.Fatalf("removed mode still accepted: %s: %v", output, err)
			}
			if _, err := os.Stat(data); !os.IsNotExist(err) {
				t.Fatalf("removed mode created data: %v", err)
			}
		})
	}
	dependencies, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").Output()
	if err != nil || strings.Contains(string(dependencies), "/internal/testutil") {
		t.Fatalf("product links test fixtures: %s: %v", dependencies, err)
	}
}

func TestLongTaskLimitsAreConfigurable(t *testing.T) {
	for _, key := range []string{"COCOGEM_RUN_TIMEOUT", "COCOGEM_STEP_TIMEOUT", "COCOGEM_FIRST_RESPONSE_TIMEOUT", "COCOGEM_STALL_TIMEOUT", "COCOGEM_STALL_ACTION"} {
		t.Setenv(key, "")
	}
	limits, err := loadLimits()
	if err != nil {
		t.Fatal(err)
	}
	if limits.RunTimeout != 0 || limits.StepTimeout != 0 || limits.FirstResponse.String() != "10m0s" || limits.Stall.String() != "15m0s" || limits.StallAction != "warn" {
		t.Fatalf("unset limits did not use the long-task defaults: %+v", limits)
	}
	for _, key := range []string{"COCOGEM_RUN_TIMEOUT", "COCOGEM_STEP_TIMEOUT", "COCOGEM_FIRST_RESPONSE_TIMEOUT", "COCOGEM_STALL_TIMEOUT"} {
		t.Setenv(key, "0")
	}
	limits, err = loadLimits()
	if err != nil {
		t.Fatal(err)
	}
	if limits.RunTimeout != 0 || limits.StepTimeout != 0 || limits.FirstResponse != 0 || limits.Stall != 0 || limits.StallAction != "warn" {
		t.Fatalf("explicit zero was not preserved: %+v", limits)
	}
	t.Setenv("COCOGEM_RUN_TIMEOUT", "2h")
	t.Setenv("COCOGEM_STEP_TIMEOUT", "45m")
	t.Setenv("COCOGEM_FIRST_RESPONSE_TIMEOUT", "3m")
	t.Setenv("COCOGEM_STALL_TIMEOUT", "8m")
	t.Setenv("COCOGEM_STALL_ACTION", "stop")
	limits, err = loadLimits()
	if err != nil {
		t.Fatal(err)
	}
	if limits.RunTimeout.String() != "2h0m0s" || limits.StepTimeout.String() != "45m0s" || limits.FirstResponse.String() != "3m0s" || limits.Stall.String() != "8m0s" || limits.StallAction != "stop" {
		t.Fatalf("configured limits not applied: %+v", limits)
	}
	t.Setenv("COCOGEM_RUN_TIMEOUT", "not-a-duration")
	if _, err := loadLimits(); err == nil {
		t.Fatal("invalid duration accepted")
	}
	t.Setenv("COCOGEM_RUN_TIMEOUT", "-1s")
	if _, err := loadLimits(); err == nil {
		t.Fatal("negative duration accepted")
	}
	t.Setenv("COCOGEM_RUN_TIMEOUT", "0")
	t.Setenv("COCOGEM_STALL_ACTION", "pause")
	if _, err := loadLimits(); err == nil {
		t.Fatal("invalid stall action accepted")
	}
}

func TestParallelRunConfiguration(t *testing.T) {
	t.Setenv("COCOGEM_MAX_PARALLEL_RUNS", "")
	parallel, err := loadParallelRuns()
	if err != nil || parallel != engine.DefaultMaxParallelRuns {
		t.Fatalf("default parallel runs = %d, %v", parallel, err)
	}
	t.Setenv("COCOGEM_MAX_PARALLEL_RUNS", "7")
	parallel, err = loadParallelRuns()
	if err != nil || parallel != 7 {
		t.Fatalf("configured parallel runs = %d, %v", parallel, err)
	}
	for _, value := range []string{"0", "-1", "33", "many"} {
		t.Setenv("COCOGEM_MAX_PARALLEL_RUNS", value)
		if _, err := loadParallelRuns(); err == nil {
			t.Fatalf("invalid parallel runs %q accepted", value)
		}
	}
}

func TestHistoryBudgetConfiguration(t *testing.T) {
	for _, key := range []string{"COCOGEM_HISTORY_MESSAGES", "COCOGEM_HISTORY_TOKENS"} {
		t.Setenv(key, "")
	}
	limits, err := loadHistoryLimits()
	if err != nil || limits != engine.DefaultHistoryLimits() {
		t.Fatalf("default history limits = %+v, %v", limits, err)
	}
	t.Setenv("COCOGEM_HISTORY_MESSAGES", "320")
	t.Setenv("COCOGEM_HISTORY_TOKENS", "1000000")
	limits, err = loadHistoryLimits()
	if err != nil || limits.Messages != 320 || limits.Tokens != 1000000 {
		t.Fatalf("configured history limits = %+v, %v", limits, err)
	}
	for _, value := range []string{"0", "-1", "2001", "many"} {
		t.Setenv("COCOGEM_HISTORY_MESSAGES", value)
		if _, err := loadHistoryLimits(); err == nil {
			t.Fatalf("invalid history messages %q accepted", value)
		}
	}
	t.Setenv("COCOGEM_HISTORY_MESSAGES", "128")
	for _, value := range []string{"0", "1023", "2000001", "many"} {
		t.Setenv("COCOGEM_HISTORY_TOKENS", value)
		if _, err := loadHistoryLimits(); err == nil {
			t.Fatalf("invalid history tokens %q accepted", value)
		}
	}
}

func TestSearchProviderSelection(t *testing.T) {
	for _, test := range []struct {
		key, provider string
		enabled       bool
		name          string
	}{
		{"", "auto", true, "bing+duckduckgo"},
		{"brave-key", "auto", true, "brave"},
		{"", "bing", true, "bing+duckduckgo"},
		{"", "off", false, ""},
		{"", "brave", false, ""},
	} {
		web, err := newWeb(test.key, test.provider, "")
		if err != nil {
			t.Fatal(err)
		}
		if web.SearchEnabled() != test.enabled || web.SearchProvider() != test.name {
			t.Fatalf("%s/%s: enabled=%v provider=%s", test.key, test.provider, web.SearchEnabled(), web.SearchProvider())
		}
	}
	if _, err := newWeb("", "unexpected", ""); err == nil {
		t.Fatal("unknown search provider accepted")
	}
}

func TestWebProxyConfiguration(t *testing.T) {
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		t.Setenv(key, "")
	}
	if _, err := newWeb("", "auto", "env"); err != nil {
		t.Fatalf("empty env proxy configuration must go direct: %v", err)
	}
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:18080")
	web, err := newWeb("", "auto", "env")
	if err != nil || !web.SearchEnabled() {
		t.Fatalf("env proxy was not applied: %v", err)
	}
	if _, err := newWeb("", "auto", "file:///tmp/proxy"); err == nil {
		t.Fatal("unsupported proxy scheme accepted")
	}
}

func TestWebProxySelectionPriority(t *testing.T) {
	var envHits, explicitHits atomic.Int32
	newProxy := func(hits *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "proxied evidence")
		}))
	}
	envProxy, explicitProxy := newProxy(&envHits), newProxy(&explicitHits)
	defer envProxy.Close()
	defer explicitProxy.Close()
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		t.Setenv(key, "")
	}

	t.Setenv("HTTPS_PROXY", envProxy.URL)
	web, err := newWeb("", "auto", "env")
	if err != nil {
		t.Fatal(err)
	}
	if source, err := web.Fetch(context.Background(), "http://example.com/env"); err != nil || source.Content != "proxied evidence" || envHits.Load() != 1 {
		t.Fatalf("env proxy was not used: source=%+v hits=%d err=%v", source, envHits.Load(), err)
	}

	web, err = newWeb("", "auto", explicitProxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	if source, err := web.Fetch(context.Background(), "http://example.com/explicit"); err != nil || source.Content != "proxied evidence" || explicitHits.Load() != 1 || envHits.Load() != 1 {
		t.Fatalf("explicit proxy did not win over env: source=%+v env=%d explicit=%d err=%v", source, envHits.Load(), explicitHits.Load(), err)
	}

	t.Setenv("HTTPS_PROXY", "file:///not-a-proxy")
	if _, err := newWeb("", "auto", ""); err != nil {
		t.Fatalf("explicit empty configuration consulted env: %v", err)
	}
}

func TestSystemProxyReadFailureStopsStartup(t *testing.T) {
	original := detectSystemProxy
	defer func() { detectSystemProxy = original }()
	detectSystemProxy = func() (string, error) { return "", errors.New("scutil timed out") }
	if _, err := newWeb("", "auto", "system"); err == nil || !strings.Contains(err.Error(), "scutil timed out") {
		t.Fatalf("system proxy read failure was hidden by a direct fallback: %v", err)
	}
	detectSystemProxy = func() (string, error) { return "", nil }
	if _, err := newWeb("", "auto", "system"); err != nil {
		t.Fatalf("no configured system proxy must allow direct access: %v", err)
	}
}

func TestParseSystemProxy(t *testing.T) {
	const full = `<dictionary> {
  ExceptionsList : <array> {
    0 : *.local
    1 : 192.168.0.0/16
  }
  HTTPEnable : 1
  HTTPPort : 18080
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 18443
  HTTPSProxy : proxy.example
  SOCKSEnable : 1
  SOCKSPort : 11080
  SOCKSProxy : 127.0.0.1
}`
	for _, tc := range []struct{ name, text, want string }{
		{"https preferred", full, "http://proxy.example:18443"},
		{"http fallback", "HTTPEnable : 1\nHTTPPort : 18080\nHTTPProxy : 127.0.0.1", "http://127.0.0.1:18080"},
		{"socks fallback", "SOCKSEnable : 1\nSOCKSPort : 11080\nSOCKSProxy : 127.0.0.1", "socks5://127.0.0.1:11080"},
		{"ipv6 host", "HTTPEnable : 1\nHTTPPort : 18080\nHTTPProxy : ::1", "http://[::1]:18080"},
		{"disabled", "HTTPEnable : 0\nHTTPPort : 18080\nHTTPProxy : 127.0.0.1", ""},
		{"disabled https falls back to socks", "HTTPSEnable : 0\nHTTPSPort : 18443\nHTTPSProxy : proxy.example\nSOCKSEnable : 1\nSOCKSPort : 11080\nSOCKSProxy : 127.0.0.1", "socks5://127.0.0.1:11080"},
		{"pac only", "ProxyAutoConfigEnable : 1\nProxyAutoConfigURLString : http://127.0.0.1:18080/proxy.pac", ""},
		{"incomplete", "HTTPSEnable : 1\nHTTPSProxy : proxy.example", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseSystemProxy(tc.text); got != tc.want {
				t.Fatalf("parseSystemProxy()=%q want %q", got, tc.want)
			}
		})
	}
}

func TestSystemProxyIsOptInAndRoutesWebTraffic(t *testing.T) {
	requests := []string{}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.String())
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://127.0.0.1/private", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "proxied evidence")
	}))
	defer proxy.Close()
	calls := 0
	original := detectSystemProxy
	detectSystemProxy = func() (string, error) {
		calls++
		return proxy.URL, nil
	}
	defer func() { detectSystemProxy = original }()

	if _, err := newWeb("", "auto", ""); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatal("system proxy was consulted without explicit opt-in")
	}
	web, err := newWeb("", "auto", "system")
	if err != nil || calls != 1 {
		t.Fatalf("system proxy was not applied: calls=%d err=%v", calls, err)
	}
	if web.ProxyURL() != proxy.URL {
		t.Fatalf("resolved proxy was not exposed for native children: %q", web.ProxyURL())
	}
	source, err := web.Fetch(context.Background(), "http://example.com/article")
	if err != nil || source.Content != "proxied evidence" || len(requests) != 1 {
		t.Fatalf("request did not reach the proxy: source=%+v requests=%v err=%v", source, requests, err)
	}
	if _, err := web.Fetch(context.Background(), "http://example.com/redirect"); err == nil {
		t.Fatal("private redirect was followed")
	}
	if len(requests) != 2 {
		t.Fatalf("private redirect escaped the URL policy: %v", requests)
	}
}

func TestLiveSystemProxySearch(t *testing.T) {
	if os.Getenv("COCOGEM_LIVE_SYSTEM_PROXY") != "1" {
		t.Skip("set COCOGEM_LIVE_SYSTEM_PROXY=1 to exercise the configured OS proxy")
	}
	if proxy, err := readSystemProxy(); err != nil {
		t.Fatal(err)
	} else if proxy == "" {
		t.Skip("no OS-configured HTTP/HTTPS/SOCKS proxy")
	}
	web, err := newWeb("", "auto", "system")
	if err != nil {
		t.Fatal(err)
	}
	sources, err := web.Search(context.Background(), "golang")
	if err != nil || len(sources) == 0 {
		t.Fatalf("live search through the system proxy failed: %v", err)
	}
	source, err := web.Fetch(context.Background(), "https://example.com/")
	if err != nil || source.Content == "" {
		t.Fatalf("live fetch through the system proxy failed: %v", err)
	}
	t.Logf("provider=%s results=%d first=%s fetched=%s", web.SearchProvider(), len(sources), sources[0].URL, source.URL)
}

func TestResolveProxySettingDefaultsToAutoAndHonorsExplicitOptOut(t *testing.T) {
	t.Setenv("COCOGEM_WEB_PROXY", "http://127.0.0.1:7897")
	if got := resolveProxySetting(); got != "http://127.0.0.1:7897" {
		t.Fatalf("explicit proxy=%q want http://127.0.0.1:7897", got)
	}
	t.Setenv("COCOGEM_WEB_PROXY", "")
	if got := resolveProxySetting(); got != "" {
		t.Fatalf("explicit empty opt-out=%q want empty", got)
	}
	_ = os.Unsetenv("COCOGEM_WEB_PROXY")
	if got := resolveProxySetting(); got != "auto" {
		t.Fatalf("unset COCOGEM_WEB_PROXY=%q want auto", got)
	}
}

func TestAutoProxyPrefersSystemThenEnvIncludingAllProxy(t *testing.T) {
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "auto proxied")
	}))
	defer proxy.Close()

	original := detectSystemProxy
	defer func() { detectSystemProxy = original }()

	// System proxy takes precedence when configured.
	detectSystemProxy = func() (string, error) { return proxy.URL, nil }
	t.Setenv("ALL_PROXY", "http://127.0.0.1:19999")
	web, err := newWeb("", "auto", "auto")
	if err != nil || web.ProxyURL() != proxy.URL {
		t.Fatalf("auto system proxy = %q, err = %v", web.ProxyURL(), err)
	}

	// Falls back cleanly to env (including ALL_PROXY) when system proxy is empty.
	detectSystemProxy = func() (string, error) { return "", nil }
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		t.Setenv(key, "")
	}
	t.Setenv("ALL_PROXY", proxy.URL)
	web, err = newWeb("", "auto", "auto")
	if err != nil || web.ProxyURL() != proxy.URL {
		t.Fatalf("auto ALL_PROXY fallback = %q, err = %v", web.ProxyURL(), err)
	}
	if _, err := web.Fetch(context.Background(), "http://example.com/auto"); err != nil || hits.Load() != 1 {
		t.Fatalf("auto proxy fetch failed: hits=%d err=%v", hits.Load(), err)
	}

	// "off" disables proxy even if system/env proxies are present.
	detectSystemProxy = func() (string, error) { return proxy.URL, nil }
	web, err = newWeb("", "auto", "off")
	if err != nil || web.ProxyURL() != "" {
		t.Fatalf("off proxy leaked %q (err=%v)", web.ProxyURL(), err)
	}
}

func TestEventsArchiveDaysConfiguration(t *testing.T) {
	t.Setenv("COCOGEM_EVENTS_ARCHIVE_DAYS", "")
	if days, err := loadEventsArchiveDays(); err != nil || days != 30 {
		t.Fatalf("default archive days = %d, err = %v (want 30)", days, err)
	}
	t.Setenv("COCOGEM_EVENTS_ARCHIVE_DAYS", "0")
	if days, err := loadEventsArchiveDays(); err != nil || days != 0 {
		t.Fatalf("explicit zero archive days = %d, err = %v", days, err)
	}
	t.Setenv("COCOGEM_EVENTS_ARCHIVE_DAYS", "60")
	if days, err := loadEventsArchiveDays(); err != nil || days != 60 {
		t.Fatalf("configured archive days = %d, err = %v", days, err)
	}
	for _, bad := range []string{"-1", "abc", "4000"} {
		t.Setenv("COCOGEM_EVENTS_ARCHIVE_DAYS", bad)
		if _, err := loadEventsArchiveDays(); err == nil {
			t.Fatalf("invalid archive days %q accepted", bad)
		}
	}
}

func TestListenLoopbackAndFallback(t *testing.T) {
	if _, err := listenLoopback("0.0.0.0:8741", false); err == nil {
		t.Fatal("non-loopback listener was accepted")
	}
	if _, err := listenLoopback("not-an-addr", true); err == nil {
		t.Fatal("invalid listener address was accepted")
	}
	ephemeral, err := listenLoopback("127.0.0.1:0", false)
	if err != nil {
		t.Fatalf("ephemeral loopback listener failed: %v", err)
	}
	defer ephemeral.Close()
	occupied := ephemeral.Addr().String()
	_, port, err := net.SplitHostPort(occupied)
	if err != nil || port == "0" {
		t.Fatalf("unexpected ephemeral address %q: %v", occupied, err)
	}
	if ln, err := listenLoopback(occupied, false); err == nil {
		_ = ln.Close()
		t.Fatalf("occupied port %s succeeded without fallback", occupied)
	}
	fallback, err := listenLoopback(occupied, true)
	if err != nil {
		t.Fatalf("occupied port %s failed with fallback enabled: %v", occupied, err)
	}
	defer fallback.Close()
	if fallback.Addr().String() == occupied {
		t.Fatalf("fallback reused occupied address %s", occupied)
	}
}

func TestDesktopReadySignalAndStdinEOFShutdown(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "cocogem-server")
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build server: %s: %v", output, err)
	}
	webDir := filepath.Join(dir, "web")
	if err := os.MkdirAll(webDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<!doctype html><title>test</title>"), 0644); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(dir, "data")
	cmd := exec.Command(binary, "--listen", "127.0.0.1:0", "--fallback-port", "--exit-on-stdin-eof", "--web-dir", webDir)
	cmd.Env = append(os.Environ(), "COCOGEM_DATA_DIR="+dataDir, "COCOGEM_SEARCH_PROVIDER=off", "COCOGEM_WEB_PROXY=off")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
	}()

	readyCh := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			if rest, ok := strings.CutPrefix(line, "COCOGEM_READY "); ok {
				readyCh <- strings.TrimSpace(rest)
				return
			}
		}
		close(readyCh)
	}()

	var readyURL string
	select {
	case readyURL = <-readyCh:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for COCOGEM_READY")
	}
	if !strings.HasPrefix(readyURL, "http://127.0.0.1:") || !strings.HasSuffix(readyURL, "/") {
		t.Fatalf("unexpected COCOGEM_READY URL: %q", readyURL)
	}
	resp, err := http.Get(readyURL + "auth/status")
	if err != nil {
		t.Fatalf("GET auth/status failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET auth/status status=%d want 200", resp.StatusCode)
	}

	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	select {
	case err := <-waitCh:
		if err != nil {
			t.Fatalf("server did not exit cleanly on stdin EOF: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for server exit on stdin EOF")
	}
}
