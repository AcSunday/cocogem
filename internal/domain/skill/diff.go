package skill

import (
	"fmt"
	"strings"
)

// UnifiedDiff computes a clean, bounded unified diff between two Markdown texts.
func UnifiedDiff(fromLabel, toLabel, before, after string) string {
	before = strings.ReplaceAll(before, "\r\n", "\n")
	after = strings.ReplaceAll(after, "\r\n", "\n")
	if before == after {
		return ""
	}
	a := splitLines(before)
	b := splitLines(after)

	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", fromLabel, toLabel)

	// Guard against quadratic memory on unexpectedly huge files.
	if len(a)*len(b) > 400_000 {
		fmt.Fprintf(&out, "@@ -1,%d +1,%d @@\n", len(a), len(b))
		for _, line := range a {
			out.WriteString("-" + line + "\n")
		}
		for _, line := range b {
			out.WriteString("+" + line + "\n")
		}
		return out.String()
	}

	// Standard LCS DP matrix.
	n, m := len(a), len(b)
	dp := make([]int, (n+1)*(m+1))
	idx := func(i, j int) int { return i*(m+1) + j }
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[idx(i, j)] = dp[idx(i+1, j+1)] + 1
			} else {
				x, y := dp[idx(i+1, j)], dp[idx(i, j+1)]
				if x > y {
					dp[idx(i, j)] = x
				} else {
					dp[idx(i, j)] = y
				}
			}
		}
	}

	type diffOp struct {
		tag  byte // ' ', '-', '+'
		line string
	}
	var ops []diffOp
	i, j := 0, 0
	for i < n && j < m {
		if a[i] == b[j] {
			ops = append(ops, diffOp{' ', a[i]})
			i++
			j++
		} else if dp[idx(i+1, j)] >= dp[idx(i, j+1)] {
			ops = append(ops, diffOp{'-', a[i]})
			i++
		} else {
			ops = append(ops, diffOp{'+', b[j]})
			j++
		}
	}
	for i < n {
		ops = append(ops, diffOp{'-', a[i]})
		i++
	}
	for j < m {
		ops = append(ops, diffOp{'+', b[j]})
		j++
	}

	const ctxLines = 3
	// Find hunk ranges around changes.
	type hunk struct{ start, end int }
	var hunks []hunk
	for k, op := range ops {
		if op.tag == ' ' {
			continue
		}
		s := max(0, k-ctxLines)
		e := min(len(ops), k+ctxLines+1)
		if len(hunks) > 0 && s <= hunks[len(hunks)-1].end {
			hunks[len(hunks)-1].end = e
		} else {
			hunks = append(hunks, hunk{s, e})
		}
	}

	for _, h := range hunks {
		aStart, bStart := 1, 1
		for k := 0; k < h.start; k++ {
			if ops[k].tag != '+' {
				aStart++
			}
			if ops[k].tag != '-' {
				bStart++
			}
		}
		aCount, bCount := 0, 0
		for k := h.start; k < h.end; k++ {
			if ops[k].tag != '+' {
				aCount++
			}
			if ops[k].tag != '-' {
				bCount++
			}
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", aStart, aCount, bStart, bCount)
		for k := h.start; k < h.end; k++ {
			out.WriteByte(ops[k].tag)
			out.WriteString(ops[k].line)
			out.WriteByte('\n')
		}
	}
	return out.String()
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}
