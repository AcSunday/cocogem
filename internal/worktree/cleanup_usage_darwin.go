package worktree

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func externalUse(ctx context.Context, path string) bool {
	if strings.ContainsAny(path, "\r\n\t") {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-F0n", "-u", strconv.Itoa(os.Geteuid()))
	cmd.Env = []string{"LC_ALL=en_US.UTF-8"}
	output, err := cmd.Output()
	if err != nil || len(output) == 0 {
		return true
	}
	for _, field := range splitNUL(output) {
		if name, ok := strings.CutPrefix(strings.TrimLeft(field, "\n"), "n"); ok && usingPath(path, name) {
			return true
		}
	}
	return false
}
