package mcpserver

import "slices"

// liveSessionTools are the tools whose handlers reach a live browser session
// through the RuntimeHub. Over `fw mcp` that hub is RemoteHub, so every one of
// them must have a forwarding path there.
var liveSessionTools = []string{
	"fw_a11y_audit",
	"fw_browser_close", "fw_browser_list", "fw_browser_open",
	"fw_break_config", "fw_breaks", "fw_probes", "fw_stack",
	"fw_component", "fw_component_tree", "fw_highlight",
	"fw_console", "fw_network", "fw_screenshot", "fw_wait_for",
	"fw_crash_report", "fw_navigate", "fw_owner_tree", "fw_reload", "fw_session_list",
	"fw_signal_get", "fw_signal_list", "fw_signal_set", "fw_trace_causal",
	"fw_drive", "fw_inspect", "fw_profile", "fw_replay_run", "fw_snapshot", "fw_why",
	"fw_recording_start", "fw_recording_stop",
	"fw_net_fault", "fw_offline",
	"fw_emulate", "fw_matrix",
	"fw_cpu_profile", "fw_metrics", "fw_trace", "fw_wasm_debug",
	"fw_css_coverage", "fw_styles",
	"fw_permissions", "fw_storage", "fw_targets", "fw_webauthn",
}

// LiveSessionTools returns the names of the MCP tools that act on a live
// browser session, sorted. The real-browser contract test calls each of them
// over both transports.
func LiveSessionTools() []string {
	out := slices.Clone(liveSessionTools)
	slices.Sort(out)
	return out
}
