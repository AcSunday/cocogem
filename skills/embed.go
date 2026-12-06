// Package skills exports the built-in read-only collaboration skill assets.
package skills

import "embed"

// BuiltinFS embeds only the explicit Markdown skill tree so stray files such as
// .DS_Store never enter the bundle.
//
//go:embed BOOTSTRAP.md _shared/references/*.md */SKILL.md */references/*.md
var BuiltinFS embed.FS
