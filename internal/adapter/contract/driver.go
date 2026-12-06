package contract

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
)

// Observe persists visible execution facts. Returning an error stops the run.
type Observe func(kind string, data map[string]any) error

// Execute is a permission-checked host tool handler.
type Execute func(context.Context, string, json.RawMessage) (string, error)

// Runner owns one invocation's model and tool lifecycle.
type Runner interface {
	Run(context.Context, Request, Execute, Observe) error
}

// ExecutorInfo distinguishes an installed CLI from one supported by this adapter.
type ExecutorInfo struct {
	ID           string   `json:"id"`
	Installed    bool     `json:"installed"`
	Version      string   `json:"version"`
	Supported    bool     `json:"supported"`
	Reason       string   `json:"reason"`
	Adapter      string   `json:"adapter"`
	Isolation    string   `json:"isolation"`
	Program      string   `json:"program,omitempty"`
	Identity     string   `json:"identity,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// RunOptions carries adapter invocation overrides used by isolation probes and
// tests; production callers pass the zero value.
type RunOptions struct {
	SkipCheck        bool
	Model            string
	Adapter          AdapterInfo
	Command          func(string, ...string) *exec.Cmd
	DefaultProxy     string
	Settings         map[string]any
	ExtraArgs        []string
	ExtraEnv         map[string]string
	ProbeURL         string
	CodexProbe       bool
	AllowLocalEgress bool
	EgressRoots      *x509.CertPool
}

// EffectiveProxy resolves the outbound proxy for one invocation. Probe runs
// with SkipCheck clear DefaultProxy so local fake endpoints stay direct.
func (o RunOptions) EffectiveProxy(req Request) string {
	if req.NativeProxy != "" {
		return req.NativeProxy
	}
	if o.SkipCheck {
		return ""
	}
	return o.DefaultProxy
}

// RunFunc invokes a driver with explicit RunOptions (used by probe isolation).
type RunFunc func(ctx context.Context, req Request, exec Execute, obs Observe, opts RunOptions) error

// Driver is the per-CLI execution & connection contract implemented by each
// subpackage (claude, codex, agy, pi, opencode).
type Driver interface {
	ID() string
	Run(ctx context.Context, req Request, exec Execute, obs Observe, opts RunOptions) error
	InspectConnection(ctx context.Context, model, thinking string) (ConnectionInfo, error)
	ModelOptions(ctx context.Context, model string) (ModelOptions, error)
}

// AppendFailure keeps every independent leaf failure and drops only an exact
// duplicate sentinel instance.
func AppendFailure(failures []error, err error) []error {
	if err == nil {
		return failures
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, inner := range joined.Unwrap() {
			failures = AppendFailure(failures, inner)
		}
		return failures
	}
	for _, existing := range failures {
		if existing == err {
			return failures
		}
	}
	return append(failures, err)
}

// ConnectionDigest computes the deterministic non-secret SHA-256 identity of a
// JSON-serializable connection description.
func ConnectionDigest(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

// RedactedConfigDigest hashes JSON configuration while excluding rotating
// secret fields so connection identity stays stable and non-secret.
func RedactedConfigDigest(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return "invalid"
	}
	var redact func(any)
	redact = func(v any) {
		switch current := v.(type) {
		case map[string]any:
			for key, child := range current {
				switch lowerASCII(key) {
				case "key", "apikey", "access", "refresh", "expires", "idtoken", "authorization", "x-api-key":
					delete(current, key)
				default:
					redact(child)
				}
			}
		case []any:
			for _, child := range current {
				redact(child)
			}
		}
	}
	redact(value)
	return ConnectionDigest(value)
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// ReadConnectionConfig reads a regular local CLI config file up to 1 MiB
// without echoing file contents in error diagnostics.
func ReadConnectionConfig(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("CLI connection configuration is not a regular file")
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("cannot read local CLI connection configuration")
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("CLI connection configuration is not a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, 1024*1024+1))
	if err != nil || len(b) > 1024*1024 {
		return nil, errors.New("CLI connection configuration exceeds its budget")
	}
	return b, nil
}

// PlanCache stores frozen per-CLI connection plans keyed by (executor, identity)
// so a later config edit cannot change what an already-authorized attempt runs.
var planCache = struct {
	sync.Mutex
	entries map[string]any
}{entries: map[string]any{}}

// RememberPlan caches an opaque CLI-specific launch plan under (executor, identity).
func RememberPlan(executor, identity string, plan any) {
	if executor == "" || identity == "" {
		return
	}
	planCache.Lock()
	planCache.entries[executor+"\x00"+identity] = plan
	planCache.Unlock()
}

// CachedPlan retrieves a previously frozen CLI-specific launch plan.
func CachedPlan(executor, identity string) (any, bool) {
	planCache.Lock()
	defer planCache.Unlock()
	v, ok := planCache.entries[executor+"\x00"+identity]
	return v, ok
}
