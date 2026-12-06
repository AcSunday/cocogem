// Package pathscope is the single source of truth for physical path
// canonicalization, recursive symlink ancestor resolution, scope containment,
// broad-directory rejection, and sensitive/denied path policy.
package pathscope

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	sensitiveNames        = []string{".git", ".cocogem", ".ssh", ".aws", ".gnupg", ".kube", "secrets", "keychains", ".netrc", ".npmrc", "login data", "key4.db", "logins.json"}
	sensitivePrefixes     = []string{".env", "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", ".git-credentials"}
	sensitiveSuffixes     = []string{".pem", ".key", ".sqlite", ".keychain", ".keychain-db"}
	testVisibleComponents = map[string]bool{"node_modules": true, "dist": true, "build": true}
	userCredentialRelDirs = []string{".ssh", ".aws", ".gnupg", ".kube", ".git-credentials", ".npmrc", ".netrc", "Library/Keychains"}
)

// SensitiveNames returns a copy of exact directory/file names treated as sensitive.
func SensitiveNames() []string { return slices.Clone(sensitiveNames) }

// SensitivePrefixes returns a copy of file/dir name prefixes treated as sensitive.
func SensitivePrefixes() []string { return slices.Clone(sensitivePrefixes) }

// SensitiveSuffixes returns a copy of file extensions/suffixes treated as sensitive.
func SensitiveSuffixes() []string { return slices.Clone(sensitiveSuffixes) }

// UserCredentialDirs returns the physical paths of default-denied credential
// directories and files under home.
func UserCredentialDirs(home string) []string {
	if home == "" {
		return nil
	}
	resolved := ResolvePhysical(home)
	if resolved == "" {
		resolved = filepath.Clean(home)
	}
	out := make([]string, 0, len(userCredentialRelDirs))
	for _, rel := range userCredentialRelDirs {
		out = append(out, filepath.Join(resolved, rel))
	}
	return out
}

// SensitiveComponent reports whether a single path component names credentials
// or private state.
func SensitiveComponent(part string) bool {
	p := strings.ToLower(part)
	for _, name := range sensitiveNames {
		if p == name {
			return true
		}
	}
	for _, prefix := range sensitivePrefixes {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	for _, suffix := range sensitiveSuffixes {
		if strings.HasSuffix(p, suffix) {
			return true
		}
	}
	return false
}

// SensitivePath reports whether any component of path matches the sensitive
// credential/state policy. It is narrower than DeniedPath so projects' own
// tests can still access node_modules, dist and build.
func SensitivePath(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if SensitiveComponent(part) {
			return true
		}
	}
	return false
}

// DeniedPath reports whether any component of path is sensitive or a private/
// generated directory hidden from host file tools.
func DeniedPath(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		p := strings.ToLower(part)
		if SensitiveComponent(p) || testVisibleComponents[p] {
			return true
		}
	}
	return false
}

// SensitiveRegex compiles a Seatbelt-compatible ASCII case-folded regex matching
// every SensitivePath component at any depth beneath root.
func SensitiveRegex(root string) string {
	alternatives := make([]string, 0, len(sensitiveNames)+len(sensitivePrefixes)+len(sensitiveSuffixes))
	for _, name := range sensitiveNames {
		alternatives = append(alternatives, asciiCaseFold(name))
	}
	for _, prefix := range sensitivePrefixes {
		alternatives = append(alternatives, asciiCaseFold(prefix)+"[^/]*")
	}
	for _, suffix := range sensitiveSuffixes {
		alternatives = append(alternatives, "[^/]+"+asciiCaseFold(suffix))
	}
	escaped := regexp.QuoteMeta(filepath.ToSlash(root))
	return "^" + escaped + "(/.*)?/(" + strings.Join(alternatives, "|") + ")(/.*)?$"
}

func asciiCaseFold(value string) string {
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z':
			out.WriteByte('[')
			out.WriteByte(c)
			out.WriteByte(c - 'a' + 'A')
			out.WriteByte(']')
		case c >= 'A' && c <= 'Z':
			out.WriteByte('[')
			out.WriteByte(c - 'A' + 'a')
			out.WriteByte(c)
			out.WriteByte(']')
		default:
			out.WriteString(regexp.QuoteMeta(value[i : i+1]))
		}
	}
	return out.String()
}

// ResolvePhysical resolves path to its real physical location by evaluating
// symlinks on the path itself or recursively on its deepest existing ancestor,
// then re-appending any non-existent trailing segments. Returns "" on failure.
func ResolvePhysical(path string) string {
	resolved, err := ResolvePhysicalStrict(path)
	if err != nil {
		return ""
	}
	return resolved
}

// ResolvePhysicalStrict behaves like ResolvePhysical and returns an error when
// path cannot be made absolute or has no resolvable ancestor.
func ResolvePhysicalStrict(path string) (string, error) {
	if path == "" {
		return "", errors.New("empty path")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return filepath.Clean(resolved), nil
	}
	remaining := []string{}
	current := filepath.Clean(absolute)
	for {
		parent := filepath.Dir(current)
		if parent == current {
			return "", errors.New("path cannot be resolved")
		}
		remaining = append([]string{filepath.Base(current)}, remaining...)
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Clean(filepath.Join(append([]string{resolved}, remaining...)...)), nil
		}
		current = parent
	}
}

// NormalizeScope produces the host-owned physical scope string for target
// relative to root. An empty root or target yields "".
func NormalizeScope(root, target string) string {
	if root == "" || target == "" {
		return ""
	}
	resolvedRoot := ResolvePhysical(root)
	if resolvedRoot == "" {
		return ""
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(resolvedRoot, target)
	}
	resolvedTarget := ResolvePhysical(target)
	if resolvedTarget == "" {
		return ""
	}
	return filepath.Clean(resolvedTarget)
}

// ResolveTarget trims quotes, expands leading ~, resolves relative paths
// against cwd, and canonicalizes symlinks via ResolvePhysical.
func ResolveTarget(target, cwd string) string {
	target = strings.TrimSpace(target)
	target = strings.Trim(target, `"'`)
	if target == "" || strings.Contains(target, "://") || strings.HasPrefix(target, "git@") {
		return ""
	}
	if target == "~" || strings.HasPrefix(target, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if target == "~" {
				target = home
			} else {
				target = filepath.Join(home, strings.TrimPrefix(target, "~/"))
			}
		}
	}
	if !filepath.IsAbs(target) {
		if cwd == "" {
			return ""
		}
		target = filepath.Join(cwd, target)
	}
	return ResolvePhysical(filepath.Clean(target))
}

// ScopeContains reports whether target is root itself or inside it. Both
// arguments must already be normalized physical paths.
func ScopeContains(root, target string) bool {
	if root == "" || target == "" {
		return false
	}
	if root == target {
		return true
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ScopeCovers resolves both root and target physically before checking containment.
func ScopeCovers(root, target string) bool {
	if root == "" || target == "" {
		return false
	}
	return ScopeContains(ResolvePhysical(root), ResolvePhysical(target))
}

// WithinAnyRoot reports whether target is physically contained in any root.
func WithinAnyRoot(target string, roots []string) bool {
	for _, root := range roots {
		if ScopeCovers(root, target) {
			return true
		}
	}
	return false
}

// BroadDirectoryScope reports whether path is too broad for a conversation-wide
// directory grant (/, /tmp, /Users, /home, user home, or first-level children
// of /, /Users, or /home). Bounded /tmp/<dir> subtrees are allowed.
func BroadDirectoryScope(path string) bool {
	if path == "" || path == "/" {
		return true
	}
	cleaned := filepath.Clean(path)
	if cleaned == "/" || cleaned == "/tmp" || cleaned == "/private/tmp" || cleaned == "/Users" || cleaned == "/home" {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cleanHome := filepath.Clean(home)
		if resolved, err := filepath.EvalSymlinks(cleanHome); err == nil {
			cleanHome = filepath.Clean(resolved)
		}
		if cleaned == cleanHome || cleaned == filepath.Clean(home) {
			return true
		}
	}
	parent := filepath.Dir(cleaned)
	if parent == "/" || parent == "/Users" || parent == "/home" {
		return true
	}
	return false
}
