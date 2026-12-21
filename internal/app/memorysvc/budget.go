package memorysvc

import "github.com/AcSunday/cocogem/internal/domain/memory"

const PolicyVersion = "local-recall/v1"

type budget struct {
	tokens       int
	millis       int64
	stop, parent string
}

// SQLite serializes calls so a retry, another page or a concurrent tool must
// account for every earlier receipt from the original logical step.
func retrievalBudget(rows []memory.QueryReceipt, mode, digest string) budget {
	b := budget{tokens: 2000, millis: 3000}
	searches, reads, stale := 0, 0, 0
	seen := map[string]bool{}
	for _, r := range rows {
		b.tokens -= r.Tokens
		b.millis -= r.ElapsedMS
		if r.Stop != "" && r.Stop != "optional_skipped" && b.stop == "" {
			b.stop = r.Stop
		}
		switch r.Mode {
		case "search":
			searches++
			b.parent = r.Key
			stale++
			for _, ref := range r.Hits {
				if !seen[ref] {
					stale = 0
				}
			}
		case "read", "source":
			reads++
		}
		for _, ref := range r.Hits {
			seen[ref] = true
		}
		if mode == "search" && r.Mode == "search" && r.Digest == digest && b.stop == "" {
			b.stop = "duplicate"
		}
	}
	switch {
	case b.stop != "":
	case b.tokens <= 0:
		b.stop = "tokens"
	case b.millis <= 0:
		b.stop = "timeout"
	case stale >= 2:
		b.stop = "no_new_hits"
	case mode == "search" && searches >= 3:
		b.stop = "search_limit"
	case (mode == "read" || mode == "source") && reads >= 3:
		b.stop = "read_limit"
	}
	return b
}
