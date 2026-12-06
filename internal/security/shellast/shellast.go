// Package shellast parses POSIX shell command lines to extract concrete
// filesystem targets and network intent for host approval scoping.
package shellast

import (
	"os"
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

// Command is the structural view of one shell command line. It is used only to
// decide which exact scope to show and ask the host for; the OS sandbox remains
// the authority for what actually executes.
//
// Parsing the POSIX shell grammar instead of splitting on whitespace removes
// classic false positives: `2>/dev/null` is a device redirect,
// `jq '.a // empty'` and `awk '/ERR/'` are program literals, and the
// executable's own path is a command rather than a data target.
type Command struct {
	// Executables are command names (argv[0] of every simple command). A path
	// here is an interpreter or tool, not an effect target.
	Executables []string
	// Targets are path-like data arguments and redirect destinations.
	Targets []string
	// Network reports a public fetch/download command, never a local effect.
	Network bool
	// depth bounds nested `sh -c` parsing so a script cannot recurse forever.
	depth int
}

// allowedDevice reports kernel data sinks that never require user approval.
func allowedDevice(path string) bool {
	switch path {
	case "/dev/null", "/dev/zero", "/dev/urandom", "/dev/random", "/dev/stdin", "/dev/stdout", "/dev/stderr":
		return true
	}
	return strings.HasPrefix(path, "/dev/fd/")
}

// Parse parses one shell command string. A parse failure is not fatal: callers
// fall back to FallbackPathTokens so an unparseable command still requests its
// plausible targets instead of running unbounded.
func Parse(command string) (Command, error) {
	return parseDepth(command, 0)
}

func parseDepth(command string, depth int) (Command, error) {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangPOSIX)).Parse(strings.NewReader(command), "")
	if err != nil {
		return Command{}, err
	}
	parsed := Command{depth: depth}
	syntax.Walk(f, func(node syntax.Node) bool {
		switch value := node.(type) {
		case *syntax.CallExpr:
			parsed.collectCall(value)
		case *syntax.Redirect:
			parsed.collectRedirect(value)
		case *syntax.Word:
			// A bare word outside a call/redirect (for example a here-string body)
			// is not a path argument.
			_ = value
		}
		return true
	})
	for _, executable := range parsed.Executables {
		switch filepath.Base(executable) {
		case "curl", "wget", "http", "https", "nc", "ssh", "scp", "rsync", "sudo":
			parsed.Network = true
		}
	}
	return parsed, nil
}

// commandWrappers invoke another command after optional flags or assignments.
var commandWrappers = map[string]bool{
	"env": true, "nohup": true, "timeout": true, "nice": true, "command": true, "exec": true,
}

// shellInterpreters execute the command string passed to -c.
var shellInterpreters = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true,
	"mksh": true, "ash": true, "fish": true, "busybox": true,
}

func (c *Command) collectCall(call *syntax.CallExpr) {
	if len(call.Args) == 0 {
		return
	}
	args := call.Args
	// Unwrap leading wrappers such as `env FOO=1 bash -c ...` or `timeout 10 sh -c ...`.
	for len(args) > 1 {
		head, ok := literalWord(args[0])
		if !ok || !commandWrappers[filepath.Base(head)] {
			break
		}
		c.Executables = appendUnique(c.Executables, head)
		base := filepath.Base(head)
		next := 1
		for next < len(args) {
			tok, tokOK := literalWord(args[next])
			if !tokOK {
				break
			}
			if tok == "--" {
				next++
				break
			}
			if strings.HasPrefix(tok, "-") {
				next++
				continue
			}
			if base == "env" && strings.Contains(tok, "=") {
				next++
				continue
			}
			if base == "timeout" && next == 1 {
				next++
				continue
			}
			break
		}
		if next >= len(args) {
			break
		}
		args = args[next:]
	}
	name, nameOK := literalWord(args[0])
	if nameOK && name != "" {
		c.Executables = appendUnique(c.Executables, name)
	}
	if nameOK && filepath.Base(name) == "git" {
		for _, word := range args[1:] {
			tok, ok := literalWord(word)
			if !ok || strings.HasPrefix(tok, "-") {
				continue
			}
			if tok == "push" || tok == "clone" {
				c.Network = true
			}
			break
		}
	}
	scriptIndex := -1
	if nameOK && shellInterpreters[filepath.Base(name)] {
		scriptIndex = shellScriptIndex(args[1:])
	}
	for index, word := range args {
		if index == 0 {
			continue
		}
		if index-1 == scriptIndex {
			if script, ok := literalText(word); ok {
				c.mergeScript(script)
			}
			continue
		}
		value, ok := literalWord(word)
		if !ok {
			continue
		}
		if attached := attachedPathValue(value); attached != "" {
			if expanded := expandTilde(attached); pathLikeWord(expanded) {
				c.Targets = appendUnique(c.Targets, expanded)
			}
			continue
		}
		expanded := expandTilde(value)
		if !pathLikeWord(expanded) {
			continue
		}
		c.Targets = appendUnique(c.Targets, expanded)
	}
}

func expandTilde(value string) string {
	if value == "~" || strings.HasPrefix(value, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if value == "~" {
				return home
			}
			return filepath.Join(home, strings.TrimPrefix(value, "~/"))
		}
	}
	return value
}

func attachedPathValue(value string) string {
	if idx := strings.Index(value, "="); idx > 0 && idx+1 < len(value) {
		rhs := value[idx+1:]
		if strings.HasPrefix(rhs, "/") || strings.HasPrefix(rhs, "~/") || strings.HasPrefix(rhs, "./") || strings.HasPrefix(rhs, "../") {
			return rhs
		}
	}
	if len(value) > 3 && value[0] == '-' && value[1] != '-' && (value[2] == '/' || strings.HasPrefix(value[2:], "~/")) {
		return value[2:]
	}
	return ""
}

// shellScriptIndex returns the argv index of a shell's -c script, or -1. A
// cluster such as -lc or -ec counts as -c, `-o option` consumes its argument,
// and `--` ends flag parsing.
func shellScriptIndex(args []*syntax.Word) int {
	for index := 0; index < len(args); index++ {
		value, ok := literalWord(args[index])
		if !ok || value == "--" || !strings.HasPrefix(value, "-") || value == "-" {
			return -1
		}
		if strings.HasPrefix(value, "--") {
			continue
		}
		letters := strings.TrimPrefix(value, "-")
		for position, letter := range letters {
			if letter == 'c' {
				if index+1 < len(args) {
					return index + 1
				}
				return -1
			}
			if letter == 'o' && position == len(letters)-1 {
				index++
				break
			}
		}
	}
	return -1
}

func (c *Command) mergeScript(script string) {
	if c.depth >= 3 {
		return
	}
	nested, err := parseDepth(script, c.depth+1)
	if err != nil {
		for _, token := range FallbackPathTokens(script) {
			if pathLikeWord(token) {
				c.Targets = appendUnique(c.Targets, token)
			}
		}
		return
	}
	for _, executable := range nested.Executables {
		c.Executables = appendUnique(c.Executables, executable)
	}
	for _, target := range nested.Targets {
		c.Targets = appendUnique(c.Targets, target)
	}
	c.Network = c.Network || nested.Network
}

func (c *Command) collectRedirect(redirect *syntax.Redirect) {
	if redirect.Word == nil {
		return
	}
	value, ok := literalWord(redirect.Word)
	if !ok || value == "" {
		return
	}
	if redirect.Op == syntax.RdrIn && allowedDevice(value) {
		return
	}
	if allowedDevice(value) || strings.HasPrefix(value, "/dev/fd/") {
		return
	}
	c.Targets = appendUnique(c.Targets, value)
}

func literalWord(word *syntax.Word) (string, bool) {
	text, quoted, ok := literalParts(word)
	if !ok {
		return "", false
	}
	if quoted && looksLikeProgramExpression(text) {
		return "", false
	}
	return text, true
}

func looksLikeProgramExpression(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	if trimmed == "//" || strings.Contains(trimmed, " // ") || strings.Contains(trimmed, " | ") {
		return true
	}
	if len(trimmed) >= 3 && trimmed[0] == '/' && trimmed[len(trimmed)-1] == '/' {
		inner := trimmed[1 : len(trimmed)-1]
		if !strings.Contains(inner, "/") {
			switch inner {
			case "tmp", "etc", "var", "usr", "bin", "sbin", "opt", "home", "Users", "Library", "System", "Volumes", "private":
				return false
			}
			return true
		}
	}
	return false
}

func literalText(word *syntax.Word) (string, bool) {
	text, _, ok := literalParts(word)
	return text, ok
}

func literalParts(word *syntax.Word) (string, bool, bool) {
	if word == nil || len(word.Parts) == 0 {
		return "", false, false
	}
	var out strings.Builder
	quoted := false
	for _, part := range word.Parts {
		switch value := part.(type) {
		case *syntax.Lit:
			out.WriteString(value.Value)
		case *syntax.SglQuoted:
			quoted = true
			out.WriteString(value.Value)
		case *syntax.DblQuoted:
			quoted = true
			for _, inner := range value.Parts {
				if lit, ok := inner.(*syntax.Lit); ok {
					out.WriteString(lit.Value)
				} else {
					return "", false, false
				}
			}
		default:
			return "", false, false
		}
	}
	return out.String(), quoted, true
}

func pathLikeWord(value string) bool {
	if value == "" || strings.HasPrefix(value, "-") || strings.Contains(value, "=") {
		return false
	}
	if strings.Contains(value, "://") || strings.HasPrefix(value, "git@") {
		return false
	}
	if strings.ContainsAny(value, "*?[]${}") || strings.Contains(value, "...") {
		return false
	}
	if strings.HasPrefix(value, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			value = filepath.Join(home, strings.TrimPrefix(value, "~"))
		}
	}
	return filepath.IsAbs(value) ||
		strings.HasPrefix(value, "./") ||
		strings.HasPrefix(value, "../") ||
		strings.ContainsRune(value, filepath.Separator)
}

// FallbackPathTokens extracts plausible filesystem arguments when POSIX
// parsing fails.
func FallbackPathTokens(command string) []string {
	if command == "" {
		return nil
	}
	replacer := strings.NewReplacer(";", " ", "|", " ", "&", " ", "<", " ", ">", " ", "\n", " ", "\t", " ", "(", " ", ")", " ", "\"", " ", "'", " ")
	tokens := strings.Fields(replacer.Replace(command))
	out := make([]string, 0, len(tokens))
	for _, token := range tokens {
		token = strings.Trim(token, `"'`)
		if token == "" || strings.HasPrefix(token, "-") || strings.Contains(token, "=") {
			continue
		}
		if strings.ContainsAny(token, "*?[]${}") {
			continue
		}
		if strings.HasPrefix(token, "~") {
			if home, err := os.UserHomeDir(); err == nil {
				token = filepath.Join(home, strings.TrimPrefix(token, "~"))
			}
		}
		if filepath.IsAbs(token) || strings.HasPrefix(token, "./") || strings.HasPrefix(token, "../") || strings.Contains(token, string(filepath.Separator)) {
			out = appendUnique(out, token)
		}
		if len(out) >= 32 {
			break
		}
	}
	return out
}

// ResolveTargets maps parsed structural targets to physical paths relative to cwd.
func ResolveTargets(parsed Command, cwd string) []string {
	out := []string{}
	for _, target := range parsed.Targets {
		resolved := pathscope.ResolveTarget(target, cwd)
		if resolved == "" {
			continue
		}
		out = appendUnique(out, resolved)
	}
	return out
}

// CommandTargets returns the resolved physical path targets of one shell command.
// Unparseable commands fall back to FallbackPathTokens.
func CommandTargets(command, cwd string) []string {
	parsed, err := Parse(command)
	if err != nil {
		out := []string{}
		for _, token := range FallbackPathTokens(command) {
			if resolved := pathscope.ResolveTarget(token, cwd); resolved != "" {
				out = appendUnique(out, resolved)
			}
		}
		return out
	}
	return ResolveTargets(parsed, cwd)
}

// CommandIsNetwork reports whether the command invokes a network/external transfer tool.
func CommandIsNetwork(command string) bool {
	parsed, err := Parse(command)
	return err == nil && parsed.Network
}

// ArgvTargets returns resolved path-like arguments of a direct argv invocation.
func ArgvTargets(argv []string, cwd string) []string {
	out := []string{}
	for index, argument := range argv {
		if index == 0 || !pathLikeWord(argument) {
			continue
		}
		if resolved := pathscope.ResolveTarget(argument, cwd); resolved != "" {
			out = appendUnique(out, resolved)
		}
	}
	return out
}

func appendUnique(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}
