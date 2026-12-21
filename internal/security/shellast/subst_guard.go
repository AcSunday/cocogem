package shellast

import (
	"fmt"
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// interactiveAgentCLIs lists local agent CLI binaries that start an interactive
// TUI and block indefinitely when invoked with zero arguments inside a command
// substitution (typically caused by unescaped Markdown backticks inside double
// quotes, such as `gh pr edit --body "... (`agy`) ..."`).
var interactiveAgentCLIs = map[string]bool{
	"agy":      true,
	"claude":   true,
	"codex":    true,
	"opencode": true,
	"pi":       true,
}

// InteractiveCLISubstitution describes a bare interactive agent CLI invocation
// inside a double-quoted string or unquoted heredoc command substitution.
type InteractiveCLISubstitution struct {
	Command  string
	Backtick bool
	Heredoc  bool
}

// RefusalMessage returns a clear, actionable refusal explaining how to pass
// literal backticks or Markdown safely without triggering shell substitution.
func (s InteractiveCLISubstitution) RefusalMessage() string {
	location := "double quotes"
	if s.Heredoc {
		location = "an unquoted heredoc"
	}
	form := fmt.Sprintf("$(%s)", s.Command)
	if s.Backtick {
		form = fmt.Sprintf("`%s`", s.Command)
	}
	return fmt.Sprintf(
		"refused shell command: unescaped command substitution %s inside %s would launch the interactive %s TUI and hang; pass Markdown via a single-quoted heredoc (--body-file - <<'EOF'), single quotes, or escaped backticks",
		form, location, s.Command,
	)
}

// FindInteractiveCLISubstitution detects a bare zero-argument invocation of an
// interactive agent CLI inside a command substitution within double quotes or
// an unquoted heredoc. Legitimate substitutions such as `$(git rev-parse HEAD)`,
// `$(agy --version)`, single-quoted strings, and single-quoted heredocs
// (`<<'EOF'`) are allowed.
func FindInteractiveCLISubstitution(command string) (InteractiveCLISubstitution, bool) {
	if strings.TrimSpace(command) == "" {
		return InteractiveCLISubstitution{}, false
	}
	return findInteractiveSubstDepth(command, 0)
}

func findInteractiveSubstDepth(command string, depth int) (InteractiveCLISubstitution, bool) {
	if depth > 3 {
		return InteractiveCLISubstitution{}, false
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangPOSIX)).Parse(strings.NewReader(command), "")
	if err != nil {
		f, err = syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
		if err != nil {
			return InteractiveCLISubstitution{}, false
		}
	}
	var hit InteractiveCLISubstitution
	found := false

	var inspectWord func(word *syntax.Word, inDbl, inHdoc bool)
	var inspectPart func(part syntax.WordPart, inDbl, inHdoc bool)
	var inspectCmdSubst func(cs *syntax.CmdSubst, inDbl, inHdoc bool)

	inspectCmdSubst = func(cs *syntax.CmdSubst, inDbl, inHdoc bool) {
		if found || cs == nil {
			return
		}
		if inDbl || inHdoc {
			for _, stmt := range cs.Stmts {
				if stmt == nil || len(stmt.Redirs) > 0 {
					continue
				}
				call, ok := stmt.Cmd.(*syntax.CallExpr)
				if !ok || len(call.Args) != 1 {
					continue
				}
				name, ok := literalWord(call.Args[0])
				if !ok || name == "" {
					continue
				}
				base := filepath.Base(name)
				if interactiveAgentCLIs[base] {
					hit = InteractiveCLISubstitution{
						Command:  base,
						Backtick: cs.Backquotes,
						Heredoc:  inHdoc && !inDbl,
					}
					found = true
					return
				}
			}
		}
		for _, stmt := range cs.Stmts {
			if found {
				return
			}
			syntax.Walk(stmt, func(n syntax.Node) bool {
				if found {
					return false
				}
				switch v := n.(type) {
				case *syntax.DblQuoted:
					for _, p := range v.Parts {
						inspectPart(p, true, inHdoc)
					}
					return false
				case *syntax.Redirect:
					if (v.Op == syntax.Hdoc || v.Op == syntax.DashHdoc) && v.Hdoc != nil {
						inspectWord(v.Hdoc, false, true)
					}
				}
				return true
			})
		}
	}

	inspectPart = func(part syntax.WordPart, inDbl, inHdoc bool) {
		if found || part == nil {
			return
		}
		switch v := part.(type) {
		case *syntax.DblQuoted:
			for _, inner := range v.Parts {
				inspectPart(inner, true, inHdoc)
			}
		case *syntax.CmdSubst:
			inspectCmdSubst(v, inDbl, inHdoc)
		case *syntax.ParamExp:
			if v.Exp != nil && v.Exp.Word != nil {
				inspectWord(v.Exp.Word, inDbl, inHdoc)
			}
			if v.Repl != nil {
				inspectWord(v.Repl.Orig, inDbl, inHdoc)
				inspectWord(v.Repl.With, inDbl, inHdoc)
			}
		}
	}

	inspectWord = func(word *syntax.Word, inDbl, inHdoc bool) {
		if found || word == nil {
			return
		}
		for _, p := range word.Parts {
			inspectPart(p, inDbl, inHdoc)
		}
	}

	syntax.Walk(f, func(node syntax.Node) bool {
		if found {
			return false
		}
		switch v := node.(type) {
		case *syntax.DblQuoted:
			for _, p := range v.Parts {
				inspectPart(p, true, false)
			}
			return false
		case *syntax.Redirect:
			if (v.Op == syntax.Hdoc || v.Op == syntax.DashHdoc) && v.Hdoc != nil {
				inspectWord(v.Hdoc, false, true)
			}
		case *syntax.CallExpr:
			if len(v.Args) >= 3 {
				if name, ok := literalWord(v.Args[0]); ok && shellInterpreters[filepath.Base(name)] {
					if idx := shellScriptIndex(v.Args[1:]); idx >= 0 {
						if script, ok := literalText(v.Args[idx+1]); ok {
							if nested, ok := findInteractiveSubstDepth(script, depth+1); ok {
								hit, found = nested, true
								return false
							}
						}
					}
				}
			}
		}
		return true
	})

	return hit, found
}
