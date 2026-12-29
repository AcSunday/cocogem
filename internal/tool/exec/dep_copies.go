package exec

import "path/filepath"

// LocalDependencyDirs describes offline dependency copies for known tools,
// inferred from tracked manifests at any nesting depth. This is a setup
// hint only. Nothing here establishes that a file is safe to delete.
func LocalDependencyDirs(tracked []string) []string {
	var dirs []string
	for _, name := range tracked {
		if filepath.Base(name) == "package.json" {
			dirs = append(dirs, filepath.Join(filepath.Dir(name), "node_modules"))
		}
	}
	return dirs
}
