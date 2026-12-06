package pi

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/security/sandbox"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
)

// piNativeSession owns the per-attempt objects for a project_autonomous Pi run.
type piNativeSession struct {
	request  contract.Request
	gate     *bridge.Bridge
	broker   *bridge.GateBroker
	sandbox  *sandbox.Native
	proxy    *bridge.EgressProxy
	workdir  string
	launch   *Plan
	probeURL string
}

func preparePiNativeSession(request contract.Request, base, workdir string, gate *bridge.Bridge, live *bridge.Liveness, launch *Plan, probeURL, upstreamProxy string) (*piNativeSession, error) {
	if request.WorkspaceRoot == "" {
		return nil, errors.New("project-autonomous native execution requires a bound project root")
	}
	sb, err := sandbox.NewNative(base)
	if err != nil {
		return nil, err
	}
	sb.ReadOnly = request.ReadOnly
	sb.AllowLoopback = true
	sb.AllowTmp = true
	sb.AddProjectRoots(request.WorkspaceRoot, request.WorkingDirectory)
	sb.AddReadOnlyRoot(request.IOInputs)
	if gitDir, commonGit := toolexec.WorktreeMeta(request.WorkspaceRoot); gitDir != "" {
		sb.AddWriteRoots(gitDir)
		if commonGit != "" {
			sb.AddReadOnlyRoot(commonGit)
			sb.AddWriteRoots(filepath.Join(commonGit, "objects"))
		}
		sb.AddDenyWrites(toolexec.GitMetadataDenies(request.WorkspaceRoot)...)
	} else if denies := toolexec.GitMetadataDenies(request.WorkspaceRoot); len(denies) > 0 {
		sb.AddDenyWrites(denies...)
	}
	session := &piNativeSession{request: request, gate: gate, sandbox: sb, workdir: workdir, launch: launch, probeURL: probeURL}
	if probeURL == "" {
		proxy, proxyErr := bridge.NewEgressProxy(func(host, method string) {
			_ = gate.Notice("native_egress_blocked", "sandboxed command attempted "+method+" "+host+"; that external write was not authorized")
		})
		if proxyErr != nil {
			return nil, errors.New("native egress policy unavailable: " + proxyErr.Error())
		}
		if err := proxy.SetUpstreamProxy(upstreamProxy); err != nil {
			proxy.Close()
			return nil, errors.New("native upstream proxy is unavailable: " + err.Error())
		}
		session.proxy = proxy
		sb.ProxyURL, sb.ProxyAddr = proxy.URL(), proxy.Addr()
		if err := sb.SetCA(proxy.CAPEM()); err != nil {
			proxy.Close()
			return nil, err
		}
	}
	staging := filepath.Join(base, "staged")
	if err := os.MkdirAll(staging, 0700); err != nil {
		session.close()
		return nil, errors.New("create private staging directory")
	}
	approver := bridge.NewNativeApprover(gate, live, request, "pi", sb)
	gate.SetApprover(approver)
	gate.SetSandbox(sb)
	// After the approver is bound, external mutating requests must ask the host
	// instead of being silently blocked, matching the Claude/OpenCode behaviour.
	bridge.WireHostEgressApproval(session.proxy, gate)
	// Every root the sandbox can write must be scanned: an inside file whose
	// inode also links outside would let a path rule modify the outside
	// original. An unscanned root is unverified and fails closed.
	scan := bridge.GateHardlinkScan(sb, request.WorkspaceRoot, request.WorkingDirectory)
	if err := bridge.ApplyGateHardlinkPolicy(gate, approver, sb, scan); err != nil {
		session.close()
		return nil, err
	}
	broker, err := bridge.NewGateBroker(approver, sb, staging, request.WorkspaceRoot, "pi")
	if err != nil {
		session.close()
		return nil, err
	}
	mountPiGateHandler(broker)
	session.broker = broker
	return session, nil
}

func (s *piNativeSession) close() {
	if s == nil {
		return
	}
	if s.broker != nil {
		s.broker.Close()
	}
	if s.proxy != nil {
		s.proxy.Close()
	}
}

func (s *piNativeSession) nativeArgs() ([]string, map[string]string, error) {
	return preparePiNative(s.request, s.workdir, s.gate, s.launch, s.broker, s.probeURL)
}

// streamPiNative runs Pi's RPC mode with the private gate extension.
func (Driver) streamPiNative(ctx context.Context, cmd *exec.Cmd, gate *bridge.Bridge, live *bridge.Liveness, session *piNativeSession, prompt string) error {
	if session == nil {
		return errors.New("the Pi native session is unavailable")
	}
	defer session.close()
	return streamPiRPC(ctx, cmd, gate, live, prompt)
}
