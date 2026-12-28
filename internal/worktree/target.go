package worktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

var errChangeScope = errors.New("请选择当前工作空间内实际需要修改的项目文件或目录")
var errChangeRepo = errors.New("无法确认目标仓库、有效提交或推送地址，已停止写入")

// ResolveChangeTarget is only called for a requested project edit. It starts
// from a concrete path, never a recursive search for the first repository.
func ResolveChangeTarget(ctx context.Context, workspaceRoot, requested string) (*domtask.ChangeTarget, error) {
	if workspaceRoot == "" || !filepath.IsLocal(requested) || len(requested) > 4096 || strings.ContainsRune(requested, 0) || pathscope.DeniedPath(requested) {
		return nil, errChangeScope
	}
	base, err := canonical(workspaceRoot)
	if err != nil || pathscope.DeniedPath(base) {
		return nil, errChangeScope
	}
	path := filepath.Join(base, requested)
	if !pathscope.ScopeContains(base, path) || pathscope.ResolvePhysical(path) != path {
		return nil, errChangeScope
	}
	// New files may not exist yet. Stop at the closest existing directory.
	dir := path
	for {
		info, err := os.Lstat(dir)
		if err == nil && info.IsDir() {
			break
		}
		if dir == base || err != nil && !os.IsNotExist(err) || err == nil && !info.Mode().IsRegular() {
			return nil, errChangeScope
		}
		dir = filepath.Dir(dir)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	read := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
		cmd.Dir = dir
		cmd.Env = gitEnvironment()
		out, err := cmd.Output()
		return strings.TrimSuffix(string(out), "\n"), err
	}
	top, gitErr := read("rev-parse", "--show-toplevel")
	if gitErr != nil {
		if _, err := exec.LookPath("git"); err != nil {
			return nil, errChangeRepo
		}
		// A broken checkout, a bare repo or a refused Git inspection must
		// never enter the file-copy path.
		if _, err := read("rev-parse", "--git-dir"); err == nil {
			return nil, errChangeRepo
		}
		for p := dir; ; p = filepath.Dir(p) {
			if _, err := os.Lstat(filepath.Join(p, ".git")); !os.IsNotExist(err) {
				return nil, errChangeRepo
			}
			if p == base {
				break
			}
		}
		if dir == base && path != base && filepath.Dir(path) != base {
			return nil, errChangeScope
		}
		if err := checkLocalDirectory(ctx, dir); err != nil {
			return nil, err
		}
		return changeTarget(dir, dir, "", "", false)
	}
	top, err = canonical(top)
	if err != nil || !pathscope.ScopeContains(base, top) || !pathscope.ScopeContains(top, dir) || pathscope.DeniedPath(top) {
		return nil, errChangeScope
	}
	if _, err := read("rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil {
		return nil, errChangeRepo
	}
	metadata, err := read("rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, errChangeRepo
	}
	metadata, err = canonical(metadata)
	if err != nil || !pathscope.ScopeContains(base, metadata) {
		return nil, errChangeScope
	}
	if marker, err := os.Lstat(filepath.Join(top, ".git")); err != nil || marker.Mode()&os.ModeSymlink != 0 {
		return nil, errChangeRepo
	}
	remote, err := changeOrigin(ctx, top)
	if err != nil {
		return nil, err
	}
	branch := detectBaseBranch(read)
	if domws.ValidateWorkspacePRConfig(remote, branch, "", "", nil) != nil {
		return nil, errChangeRepo
	}
	return changeTarget(top, metadata, remote, branch, true)
}

func changeTarget(root, metadata, remote, base string, git bool) (*domtask.ChangeTarget, error) {
	info, err := os.Stat(metadata)
	if err != nil || !info.IsDir() {
		return nil, errChangeRepo
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, errChangeRepo
	}
	identity := digest(fmt.Sprintf("%s:%d:%d", metadata, stat.Dev, stat.Ino))
	return &domtask.ChangeTarget{Root: root, Git: git, Identity: identity, RepoURL: remote, BaseBranch: base}, nil
}

func ValidateChangeTarget(ctx context.Context, workspaceRoot string, expected *domtask.ChangeTarget) error {
	if expected == nil {
		return errChangeScope
	}
	rel, err := filepath.Rel(pathscope.ResolvePhysical(workspaceRoot), expected.Root)
	if err != nil {
		return errChangeScope
	}
	current, err := ResolveChangeTarget(ctx, workspaceRoot, rel)
	if err != nil {
		return err
	}
	if *current != *expected {
		return errors.New("项目位置、仓库或目标分支已变化，请重新核实目标")
	}
	return nil
}

func changeOrigin(ctx context.Context, root string) (string, error) {
	remotes, err := runUserGitHermeticHooks(ctx, root, "remote")
	if err != nil {
		return "", errChangeRepo
	}
	if remotes == "" {
		return "", nil
	}
	fetch, err := runUserGitHermeticHooks(ctx, root, "remote", "get-url", "--all", "origin")
	if err != nil {
		return "", errChangeRepo
	}
	push, err := runUserGitHermeticHooks(ctx, root, "remote", "get-url", "--push", "--all", "origin")
	if err != nil || fetch != push || fetch == "" || strings.ContainsAny(fetch, "\r\n\x00") {
		return "", errChangeRepo
	}
	if filepath.IsAbs(fetch) || strings.HasPrefix(fetch, "file://") {
		return "", nil
	}
	if !safeRepoURL(fetch) {
		return "", errChangeRepo
	}
	return fetch, nil
}

func safeRepoURL(value string) bool {
	if len(value) > 2048 || strings.ContainsAny(value, " \t\r\n\x00?#\\") {
		return false
	}
	if strings.HasPrefix(value, "git@") {
		host, path, ok := strings.Cut(strings.TrimPrefix(value, "git@"), ":")
		return ok && host != "" && !strings.ContainsAny(host, "/@") && strings.Contains(path, "/") && !strings.ContainsAny(path, "@:")
	}
	endpoint, err := url.Parse(value)
	if err != nil || endpoint.Hostname() == "" || endpoint.Path == "" {
		return false
	}
	switch endpoint.Scheme {
	case "https", "http":
		return endpoint.User == nil
	case "ssh":
		return endpoint.User == nil || endpoint.User.String() == "git"
	}
	return false
}

func checkLocalDirectory(ctx context.Context, root string) error {
	count := 0
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.Name() == ".git" {
			return errors.New("这里包含独立仓库，请定位要修改的具体项目，并为每个仓库分别准备变更")
		}
		if entry.IsDir() && pathscope.DeniedPath(path) {
			return filepath.SkipDir
		}
		count++
		if count > 20000 {
			return ErrSourceTooLarge
		}
		return nil
	})
}
