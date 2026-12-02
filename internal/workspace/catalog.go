package workspace

// StandardToolCatalog is the runtime host-tool catalog every member may use.
// Member tool configuration is retired: this is the single effective standard
// template, and the live permission mode, the task/role constraint, the run
// action ceiling and the conversation grants decide what may actually run.
//
// The order mirrors the historical member template so the existing UI labels and
// documentation stay accurate.
func StandardToolCatalog() []string {
	return []string{
		"list_files", "read_file", "view_image", "search_content", "git_inspect", "preview_page",
		"web_search", "fetch_url", "read_source", "publish_artifact", "publish_file",
		"write_file", "patch_file", "run_test", "run_command",
	}
}
