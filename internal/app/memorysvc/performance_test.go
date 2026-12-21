package memorysvc

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// Run with COCOGEM_MEMORY_PERF=1 on a quiet host, without the race detector.
// The first 10,000 proposals use the same write and authorization paths as
// Web requests, grouped into transactions solely to save fixture setup time.
func TestMemorySelectionTenThousand(t *testing.T) {
	if os.Getenv("COCOGEM_MEMORY_PERF") != "1" {
		t.Skip("set COCOGEM_MEMORY_PERF=1 for the 10k selection replay")
	}
	s := memoryFixture(t)
	for batch := range 100 {
		if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
			for i := range 100 {
				n := batch*100 + i
				p := sampleProposal()
				p.Topic = fmt.Sprintf("表格导出 %04d", n)
				w := "w"
				switch n % 4 {
				case 1:
					w = "other"
				case 2:
					p.Scope, p.MemberID = "member", "a"
				case 3:
					p.Scope, p.MemberID = "member", "b"
				}
				e, err := propose(tx, w, "user", p)
				if err != nil {
					return err
				}
				if _, err := decide(tx, e.ID, e.Generation, decision(e, "approve")); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	cut := id.Now()
	for _, query := range []string{"表格导出 0000", "导出", "check_test.go", "不存在的关键词"} {
		var off, on []time.Duration
		for i := range 55 {
			for j := range 2 {
				enabled := (i+j)%2 == 0
				start := time.Now()
				err := s.db.Read(t.Context(), func(tx *sqlite.Tx) error {
					if _, err := s.Constraints(tx, "w", "b"); err != nil {
						return err
					}
					if !enabled {
						return nil
					}
					p, err := s.Search(tx, "w", "b", cut, memory.Query{Text: query, Limit: 3})
					if err != nil {
						return err
					}
					if query == "不存在的关键词" {
						if len(p.Items) > 0 {
							t.Fatal("unexpected result")
						}
					} else if len(p.Items) == 0 || query == "表格导出 0000" && p.Items[0].Topic != query {
						t.Fatal("wrong first result", p.Items)
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				if i < 5 {
					continue
				}
				if enabled {
					on = append(on, time.Since(start))
				} else {
					off = append(off, time.Since(start))
				}
			}
		}
		slices.Sort(off)
		slices.Sort(on)
		t.Logf("query=%q off p50=%v p95=%v on p50=%v p95=%v", query, off[24], off[47], on[24], on[47])
		if on[47] > 100*time.Millisecond {
			t.Errorf("selection p95=%v exceeds 100ms", on[47])
		}
	}
}
