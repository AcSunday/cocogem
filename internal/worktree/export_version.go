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
// intact. Changed blobs are empty in this disposable export only. A test
// that checks file existence alone must not count as integration proof.
func (m *Manager) ExportControl(ctx context.Context, root, base, head, dest string) error {
	if !fullGitOID.MatchString(base) || !fullGitOID.MatchString(head) || root == "" {
		return errors.New("missing version for integration control")
	}
	diff, err := m.gitBinary(ctx, root, "--no-replace-objects", "diff-tree", "--no-commit-id", "--no-ext-diff", "--no-renames", "-r", "-z", "--name-only", base, head, "--")
	if err != nil {
		return err
	}
	withhold := make(map[string]bool)
	for name := range bytes.SplitSeq(diff, []byte{0}) {
		withhold[string(name)] = true
	}
	return m.exportVersion(ctx, root, head, dest, withhold)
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
		if !ok || !utf8.ValidString(path) || !filepath.IsLocal(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\\\n\r") || pathscope.SensitivePath(path) || len(fields) != 4 || fields[1] != "blob" || !fullGitOID.MatchString(fields[2]) {
			return invalid
		}
		for _, part := range strings.Split(path, "/") {
			if strings.EqualFold(part, ".git") {
				return invalid
			}
		}
		var mode os.FileMode
		switch fields[0] {
		case "100644":
			mode = 0600
		case "100755":
			mode = 0700
		default:
			return invalid
		}
		n, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil || n < 0 || n > 32<<20 || size+n > 512<<20 || len(files) >= 20000 {
			return ErrSourceTooLarge
		}
		size += n
		files = append(files, blob{path, fields[2], n, mode})
		batch.WriteString(fields[2] + "\n")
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
