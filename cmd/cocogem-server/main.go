package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/AcSunday/cocogem/internal/app/admission"
	"github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/app/evalsvc"
	"github.com/AcSunday/cocogem/internal/app/learningsvc"
	"github.com/AcSunday/cocogem/internal/app/memorysvc"
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/app/usagesvc"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/httpapi"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/tool"
	toolweb "github.com/AcSunday/cocogem/internal/tool/web"
	"github.com/AcSunday/cocogem/internal/worktree"

	builtinassets "github.com/AcSunday/cocogem/skills"
)

type rootsFlag []string

func (r *rootsFlag) String() string { return strings.Join(*r, ",") }
func (r *rootsFlag) Set(value string) error {
	resolved, err := filepath.EvalSymlinks(value)
	if err != nil {
		return err
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return err
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return errors.New("allow-root must be a directory")
	}
	*r = append(*r, resolved)
	return nil
}

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func resolveProxySetting() string {
	if value, ok := os.LookupEnv("COCOGEM_WEB_PROXY"); ok {
		return strings.TrimSpace(value)
	}
	return "auto"
}

func envProxyURL() string {
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	return ""
}

func newWeb(searchKey, provider, proxy string) (*toolweb.Web, error) {
	if provider == "" {
		provider = "auto"
	}
	var web *toolweb.Web
	switch provider {
	case "auto":
		web = toolweb.NewWebWithFallback(searchKey)
	case "brave":
		web = toolweb.NewWeb(searchKey)
	case "bing", "duckduckgo", "public":
		web = toolweb.NewWebKeyless()
	case "off":
		web = toolweb.NewWeb("")
	default:
		return nil, fmt.Errorf("COCOGEM_SEARCH_PROVIDER must be auto, brave, bing, duckduckgo, public or off")
	}
	if strings.EqualFold(proxy, "off") || strings.EqualFold(proxy, "direct") || strings.EqualFold(proxy, "none") {
		proxy = ""
	}
	if proxy == "auto" {
		if detected, err := detectSystemProxy(); err == nil && detected != "" {
			proxy = detected
		} else {
			proxy = envProxyURL()
		}
	}
	if proxy == "system" {
		detected, err := detectSystemProxy()
		if err != nil {
			return nil, err
		}
		proxy = detected
	}
	if proxy == "env" {
		proxy = envProxyURL()
	}
	if proxy != "" {
		if err := web.UseProxy(proxy); err != nil {
			return nil, err
		}
	}
	return web, nil
}

// loadLimits resolves the execution policy once at startup; explicit zero
// disables a check, while invalid or negative values refuse to start.
func loadLimits() (engine.Limits, error) {
	limits := engine.DefaultLimits()
	limits.StallAction = os.Getenv("COCOGEM_STALL_ACTION")
	if limits.StallAction == "" {
		limits.StallAction = "warn"
	}
	if limits.StallAction != "warn" && limits.StallAction != "stop" {
		return limits, errors.New("COCOGEM_STALL_ACTION must be warn or stop")
	}
	for name, target := range map[string]*time.Duration{
		"COCOGEM_RUN_TIMEOUT":            &limits.RunTimeout,
		"COCOGEM_STEP_TIMEOUT":           &limits.StepTimeout,
		"COCOGEM_FIRST_RESPONSE_TIMEOUT": &limits.FirstResponse,
		"COCOGEM_STALL_TIMEOUT":          &limits.Stall,
	} {
		value := os.Getenv(name)
		if value == "" {
			continue
		}
		parsed, err := time.ParseDuration(value)
		if err != nil || parsed < 0 {
			return limits, fmt.Errorf("%s must be a non-negative duration such as 0, 2h or 90m", name)
		}
		*target = parsed
	}
	return limits, nil
}

// loadParallelRuns resolves how many independent conversations may execute at
// once. The database still allows only one active run per conversation.
func loadParallelRuns() (int, error) {
	value := strings.TrimSpace(os.Getenv("COCOGEM_MAX_PARALLEL_RUNS"))
	if value == "" {
		return engine.DefaultMaxParallelRuns, nil
	}
	parallel, err := strconv.Atoi(value)
	if err != nil || parallel < 1 || parallel > 32 {
		return 0, errors.New("COCOGEM_MAX_PARALLEL_RUNS must be an integer from 1 to 32")
	}
	return parallel, nil
}

// loadTransientRetryLimit resolves automatic retries for replay-safe transient failures.
func loadTransientRetryLimit() (int, error) {
	value := strings.TrimSpace(os.Getenv("COCOGEM_TRANSIENT_RETRY_LIMIT"))
	if value == "" {
		return domws.DefaultRuntimePolicy().TransientRetryLimit, nil
	}
	retries, err := strconv.Atoi(value)
	if err != nil || retries < 0 || retries > 20 {
		return 0, errors.New("COCOGEM_TRANSIENT_RETRY_LIMIT must be an integer from 0 to 20")
	}
	return retries, nil
}

// loadHistoryLimits resolves the fallback shared-history budget. Members with
// an explicit context_size scale their own window instead.
func loadEventsArchiveDays() (int, error) {
	raw := strings.TrimSpace(os.Getenv("COCOGEM_EVENTS_ARCHIVE_DAYS"))
	if raw == "" {
		return store.DefaultEventsArchiveDays, nil
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days < 0 || days > 3650 {
		return 0, errors.New("COCOGEM_EVENTS_ARCHIVE_DAYS must be an integer from 0 to 3650 (0 disables archiving)")
	}
	return days, nil
}

func loadHistoryLimits() (engine.HistoryLimits, error) {
	limits := engine.DefaultHistoryLimits()
	if value := strings.TrimSpace(os.Getenv("COCOGEM_HISTORY_MESSAGES")); value != "" {
		messages, err := strconv.Atoi(value)
		if err != nil || messages < 1 || messages > 2000 {
			return limits, errors.New("COCOGEM_HISTORY_MESSAGES must be an integer from 1 to 2000")
		}
		limits.Messages = messages
	}
	if value := strings.TrimSpace(os.Getenv("COCOGEM_HISTORY_TOKENS")); value != "" {
		tokens, err := strconv.Atoi(value)
		if err != nil || tokens < 1024 || tokens > 2_000_000 {
			return limits, errors.New("COCOGEM_HISTORY_TOKENS must be an integer from 1024 to 2000000")
		}
		limits.Tokens = tokens
	}
	return limits, nil
}

func loadRuntimePolicy() (domws.RuntimePolicy, engine.Limits, engine.HistoryLimits, error) {
	limits, err := loadLimits()
	if err != nil {
		return domws.RuntimePolicy{}, limits, engine.HistoryLimits{}, err
	}
	parallelRuns, err := loadParallelRuns()
	if err != nil {
		return domws.RuntimePolicy{}, limits, engine.HistoryLimits{}, err
	}
	transientRetries, err := loadTransientRetryLimit()
	if err != nil {
		return domws.RuntimePolicy{}, limits, engine.HistoryLimits{}, err
	}
	historyLimits, err := loadHistoryLimits()
	if err != nil {
		return domws.RuntimePolicy{}, limits, historyLimits, err
	}
	rp := domws.RuntimePolicy{
		MaxParallelRuns:             parallelRuns,
		TransientRetryLimit:         transientRetries,
		FirstResponseTimeoutSeconds: int(limits.FirstResponse.Seconds()),
		StallTimeoutSeconds:         int(limits.Stall.Seconds()),
		StallAction:                 limits.StallAction,
		RunTimeoutSeconds:           int(limits.RunTimeout.Seconds()),
		StepTimeoutSeconds:          int(limits.StepTimeout.Seconds()),
		HistoryMessages:             historyLimits.Messages,
		HistoryTokens:               historyLimits.Tokens,
	}
	return rp, limits, historyLimits, nil
}

func listenLoopback(addr string, fallback bool) (net.Listener, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return nil, errors.New("v0.1 only permits loopback listeners")
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil && fallback && port != "0" {
		return net.Listen("tcp", net.JoinHostPort(host, "0"))
	}
	return listener, err
}

func run() error {
	var roots rootsFlag
	listen := flag.String("listen", "127.0.0.1:8741", "Loopback listener")
	fallbackPort := flag.Bool("fallback-port", false, "Fall back to an ephemeral loopback port if the requested port is in use")
	exitOnStdinEOF := flag.Bool("exit-on-stdin-eof", false, "Shut down gracefully when stdin reaches EOF (for desktop host lifecycle management)")
	webDir := flag.String("web-dir", "", "Built frontend directory")
	flag.Var(&roots, "allow-root", "Restrict workspace directories to this root or its descendants (repeatable; optional)")
	flag.Parse()
	listener, err := listenLoopback(*listen, *fallbackPort)
	if err != nil {
		return err
	}
	defer listener.Close()
	actualAddr := listener.Addr().String()
	if *webDir == "" {
		exe, _ := os.Executable()
		candidate := filepath.Join(filepath.Dir(exe), "web")
		if _, err := os.Stat(filepath.Join(candidate, "index.html")); err == nil {
			*webDir = candidate
		} else {
			*webDir = "web/dist"
		}
	}
	dataDir := os.Getenv("COCOGEM_DATA_DIR")
	if dataDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		dataDir = filepath.Join(base, "cocogem")
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	if err := os.Chmod(dataDir, 0700); err != nil {
		return err
	}
	models := []string{"default"}
	searchKey := os.Getenv("BRAVE_SEARCH_API_KEY")
	searchProvider := strings.ToLower(strings.TrimSpace(os.Getenv("COCOGEM_SEARCH_PROVIDER")))
	if searchProvider == "" {
		searchProvider = "auto"
	}
	web, err := newWeb(searchKey, searchProvider, resolveProxySetting())
	if err != nil {
		return err
	}
	startupRuntime, limits, historyLimits, err := loadRuntimePolicy()
	if err != nil {
		return err
	}
	eventsArchiveDays, err := loadEventsArchiveDays()
	if err != nil {
		return err
	}
	native := adapter.Provider{DefaultProxy: web.ProxyURL()}
	// External publish/deploy/install is offered only when an exact allowlist is
	// configured. There is no implicit public-web write path.
	var egress toolweb.Egress
	if hosts := strings.Split(os.Getenv("COCOGEM_EXTERNAL_EGRESS_HOSTS"), ","); len(hosts) > 0 && strings.TrimSpace(strings.Join(hosts, "")) != "" {
		egress = toolweb.NewHTTPEgress(hosts, nil)
	}
	runners := map[string]contract.Runner{}
	discover := func(ctx context.Context) []httpapi.ExecutorInfo {
		result := []httpapi.ExecutorInfo{}
		for _, item := range adapter.Discover(ctx) {
			result = append(result, httpapi.ExecutorInfo{ID: item.ID, Installed: item.Installed, Version: item.Version, Supported: item.Supported, Reason: item.Reason, Adapter: item.Adapter, Isolation: item.Isolation, Protocol: "runtime", Capabilities: item.Capabilities, CheckedAt: time.Now().UTC().Format(time.RFC3339Nano), Identity: item.Identity})
		}
		return result
	}
	executors := discover(context.Background())
	configured := false
	for _, item := range executors {
		if item.Installed {
			runners[item.ID] = native
		}
		if item.Installed && item.Supported {
			configured = true
		}
	}
	databasePath := filepath.Join(dataDir, "state.sqlite")
	if _, authErr := os.Lstat(filepath.Join(dataDir, "auth.json")); authErr == nil {
		info, statErr := os.Lstat(databasePath)
		if statErr != nil || info.Size() == 0 {
			return fmt.Errorf("existing account has no usable state.sqlite, restore a complete data directory")
		}
	} else if !os.IsNotExist(authErr) {
		return authErr
	}
	db, err := store.Open(databasePath)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *exitOnStdinEOF {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			stop()
		}()
	}
	skillRegistry, err := skill.New(builtinassets.BuiltinFS, skill.WithDataDir(filepath.Join(dataDir, "skills")))
	if err != nil {
		return err
	}
	learnSvc, err := learningsvc.New(learningsvc.Config{
		DataDir:  dataDir,
		StateDB:  db,
		Skills:   skillRegistry,
		Model:    native,
		Runners:  runners,
		Fallback: native,
	})
	if err != nil {
		return fmt.Errorf("initialize learning service: %w", err)
	}
	if err := learnSvc.Bootstrap(ctx); err != nil {
		_ = learnSvc.Close()
		return fmt.Errorf("bootstrap learning service: %w", err)
	}
	learnSvc.SetOnUpdated(func(cbCtx context.Context, runID, threadID string) {
		if runID == "" {
			return
		}
		_ = db.Write(context.WithoutCancel(cbCtx), func(tx *store.Tx) error {
			return tx.AppendEvent(runID, "", "", "learning_updated", map[string]any{"thread_id": threadID, "state": "updated"})
		})
	})
	permSvc := permissionsvc.NewWithDefaults(db, startupRuntime)
	permSvc.Skills = skillRegistry
	memSvc := memorysvc.New(db)
	taskSvc := tasksvc.New(db, permSvc)
	taskSvc.OnWorkspaceDeleted = learnSvc.OnWorkspaceDeleted
	taskSvc.OnAcceptanceFailed = func(cbCtx context.Context, wsID, thID, tkID, summary, note string) {
		_ = learnSvc.CaptureImplicitCorrection(cbCtx, wsID, thID, "", tkID, summary, note)
	}
	usageSvc := usagesvc.New(db)
	admitSvc := admission.New(db, permSvc, taskSvc, skillRegistry)
	toolRegistry := tool.Default()
	eng := &engine.Engine{
		Store: db, Memory: memSvc, Learning: learnSvc, Executions: worktree.New(db, filepath.Join(dataDir, "executions"), ""),
		Skills: skillRegistry, Tools: toolRegistry, Permissions: permSvc, Tasks: taskSvc,
		AllowedRoots: roots, AllowedModels: models, Runners: runners, Fallback: native, Adapters: native,
		Limits: limits, History: historyLimits, MaxParallelRuns: startupRuntime.MaxParallelRuns,
		Web: web, NativeProxy: web.ProxyURL(), Egress: egress,
	}
	if effectiveSettings, err := permSvc.Settings(ctx); err == nil {
		eng.ApplyRuntimePolicy(effectiveSettings.RuntimePolicy)
	} else {
		eng.ApplyRuntimePolicy(startupRuntime)
	}
	evalSvc := evalsvc.New(db, eng, dataDir)
	if _, err := evalSvc.Recover(ctx); err != nil {
		return fmt.Errorf("recover interrupted evaluation batches: %w", err)
	}
	server, err := httpapi.New(httpapi.Config{
		Host: actualAddr, AuthFile: filepath.Join(dataDir, "auth.json"), WebDir: *webDir,
		Models: models, Roots: roots, ModelConfigured: configured,
		SearchConfigured: web.SearchEnabled(), SearchProvider: web.SearchProvider(),
		Model: native, Executors: executors, Discover: discover,
		DefaultRuntimePolicy: startupRuntime, Skills: skillRegistry,
		Permissions: permSvc, Tasks: taskSvc, Usage: usageSvc, Admission: admitSvc,
		Eval: evalSvc, Learning: learnSvc, EventsArchiveDays: &eventsArchiveDays,
	}, db, eng)
	if err != nil {
		return err
	}
	if err := eng.Start(ctx); err != nil {
		return err
	}
	maintenanceDone := server.StartMaintenance(ctx)
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		_ = memSvc.RunCleanup(ctx)
	}()
	go learnSvc.Start(ctx)
	evalDone := make(chan struct{})
	go func() {
		defer close(evalDone)
		evalSvc.Start(ctx)
	}()
	// Cancel first, then wait for the scheduler, maintenance, cleanup, learning,
	// and eval goroutines so the deferred db.Close below cannot race a write.
	defer func() {
		stop()
		eng.Wait()
		maintenanceDone()
		<-cleanupDone
		learnSvc.Wait()
		_ = learnSvc.Close()
		<-evalDone
	}()
	httpServer := &http.Server{Addr: actualAddr, Handler: server.Handler(), BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	fmt.Printf("Cocogem: http://%s/\n", actualAddr)
	fmt.Printf("Data: %s\n", dataDir)
	if web.ProxyURL() != "" {
		fmt.Printf("Proxy: %s\n", web.ProxyURL())
	}
	errCh := make(chan error, 1)
	go func() { errCh <- httpServer.Serve(listener) }()
	fmt.Printf("COCOGEM_READY http://%s/\n", actualAddr)
	select {
	case err := <-eng.Errors:
		stop()
		_ = httpServer.Close()
		return fmt.Errorf("scheduler failed: %w", err)
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdown); err != nil {
			_ = httpServer.Close()
			return err
		}
		return nil
	}
	return nil
}
