package worktree

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

// ExportVersion copies plain Git blobs into a new directory in host-owned
// scratch space. Never run checkout filters, recursively follow submodules,
// or copy a live tree (which may contain other tasks' uncommitted work).
func (m *Manager) ExportVersion(ctx context.Context, root, oid, dest string) error {
	return m.exportVersion(ctx, root, oid, dest, nil)
}

// ExportControl keeps the test runner, unchanged files and directory layout
// intact. Changed/added blobs are empty in this disposable export only, while
// deleted blobs are restored from base so deletion-only changes still differ.
func (m *Manager) ExportControl(ctx context.Context, root, base, head, dest string) error {
	if !fullGitOID.MatchString(base) || !fullGitOID.MatchString(head) || root == "" {
		return errors.New("missing version for integration control")
	}
	diff, err := m.gitBinary(ctx, root, "--no-replace-objects", "diff-tree", "--no-commit-id", "--no-ext-diff", "--no-renames", "-r", "-z", "--name-status", base, head, "--")
	if err != nil {
		return err
	}
	withhold := make(map[string]bool)
	var deleted []string
	tokens := bytes.Split(diff, []byte{0})
	for i := 0; i+1 < len(tokens); i += 2 {
		status := string(tokens[i])
		name := string(tokens[i+1])
		if status == "" || name == "" {
			continue
		}
		if strings.HasPrefix(status, "D") {
			deleted = append(deleted, name)
		} else {
			withhold[name] = true
		}
	}
	if err := m.exportVersion(ctx, root, head, dest, withhold); err != nil {
		return err
	}
	if len(deleted) > 0 {
		return m.restoreDeletedBlobs(ctx, root, base, dest, deleted)
	}
	return nil
}

// TouchedCodeModule reports whether base..head added, modified, or deleted a
// source code module whose emptying would cause compile/import errors rather
// than a clean test-runner assertion failure.
func (m *Manager) TouchedCodeModule(ctx context.Context, root, base, head string) (bool, error) {
	if !fullGitOID.MatchString(base) || !fullGitOID.MatchString(head) || root == "" {
		return false, nil
	}
	diff, err := m.gitBinary(ctx, root, "--no-replace-objects", "diff-tree", "--no-commit-id", "--no-ext-diff", "--no-renames", "-r", "-z", "--name-only", base, head, "--")
	if err != nil {
		return false, err
	}
	for name := range bytes.SplitSeq(diff, []byte{0}) {
		switch strings.ToLower(filepath.Ext(string(name))) {
		case ".go", ".py", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts", ".rs", ".c", ".cc", ".cpp", ".h", ".java", ".kt", ".rb", ".sh":
			return true, nil
		}
	}
	return false, nil
}

func (m *Manager) exportVersion(ctx context.Context, root, oid, dest string, withhold map[string]bool) error {
	invalid := errors.New("cannot safely materialize the requested Git version")
	if !fullGitOID.MatchString(oid) || root == "" || !filepath.IsAbs(dest) {
		return invalid
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	if err := os.Mkdir(dest, 0700); err != nil {
		return err
	}
	tree, err := m.gitBinary(ctx, root, "--no-replace-objects", "ls-tree", "-rlz", oid)
	if err != nil {
		return err
	}
	type blob struct {
		path, id string
		size     int64
		mode     os.FileMode
	}
	var files []blob
	var batch bytes.Buffer
	var size int64
	for len(tree) > 0 {
		entry, tail, ok := bytes.Cut(tree, []byte{0})
		if !ok {
			return invalid
		}
		tree = tail
		header, path, ok := strings.Cut(string(entry), "\t")
		fields := strings.Fields(header)
		if !ok || !utf8.ValidString(path) || !filepath.IsLocal(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\\\n\r") || len(fields) != 4 || !fullGitOID.MatchString(fields[2]) {
			return invalid
		}
		for _, part := range strings.Split(path, "/") {
			if strings.EqualFold(part, ".git") {
				return invalid
			}
		}
		// Skip sensitive files (e.g. .env.example), symlinks (120000), and
		// submodules (160000) safely instead of aborting the entire export.
		if pathscope.SensitivePath(path) || fields[1] != "blob" {
			continue
		}
		var mode os.FileMode
		switch fields[0] {
		case "100644":
			mode = 0600
		case "100755":
			mode = 0700
		default:
			continue
		}
		n, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil || n < 0 || n > 32<<20 || size+n > 512<<20 || len(files) >= 20000 {
			return ErrSourceTooLarge
		}
		size += n
		files = append(files, blob{path, fields[2], n, mode})
		batch.WriteString(fields[2] + "\n")
	}
	if len(files) == 0 {
		return nil
	}
	cmd := exec.CommandContext(ctx, "git", "--no-replace-objects", "cat-file", "--batch")
	cmd.Dir, cmd.Env, cmd.Stdin = root, gitEnvironment(), &batch
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	stream := bufio.NewReader(stdout)
	for _, b := range files {
		line, err := stream.ReadString('\n')
		if err != nil || line != b.id+" blob "+strconv.FormatInt(b.size, 10)+"\n" {
			return invalid
		}
		path := filepath.Join(dest, b.path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, b.mode)
		if err != nil {
			return err
		}
		var dst io.Writer = f
		if withhold[b.path] {
			dst = io.Discard
		}
		_, copyErr := io.CopyN(dst, stream, b.size)
		closeErr := f.Close()
		end, err := stream.ReadByte()
		if copyErr != nil || closeErr != nil || err != nil || end != '\n' {
			return invalid
		}
	}
	return cmd.Wait()
}

func (m *Manager) restoreDeletedBlobs(ctx context.Context, root, base, dest string, paths []string) error {
	for _, rel := range paths {
		if !utf8.ValidString(rel) || !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.ContainsAny(rel, "\\\n\r") || pathscope.SensitivePath(rel) {
			continue
		}
		skip := false
		for _, part := range strings.Split(rel, "/") {
			if strings.EqualFold(part, ".git") {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		data, err := m.gitBinary(ctx, root, "--no-replace-objects", "show", base+":"+filepath.ToSlash(rel))
		if err != nil || int64(len(data)) > 32<<20 {
			continue
		}
		target := filepath.Join(dest, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			return err
		}
	}
	return nil
}
