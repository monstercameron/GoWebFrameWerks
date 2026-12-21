package telemetry

import "testing"

func TestClassify(t *testing.T) {
	wasmExec := []Frame{{Function: "writeSync", URL: "http://h/wasm_exec.js", Line: 10}}
	wasmFrame := []Frame{{Function: "main.crash", URL: "http://h/app.wasm"}}
	tests := []struct {
		name      string
		kind      string
		cdpSource string
		text      string
		stack     []Frame
		want      string
	}{
		{"csp from log", KindLog, "security", "Refused to load the script", nil, SourceCSP},
		{"csp by text", KindConsole, "", "Refused ... violates the following Content Security Policy directive", nil, SourceCSP},
		{"network log", KindLog, "network", "Failed to load resource: 403", nil, SourceNetwork},
		{"go panic", KindConsole, "", "panic: runtime error: index out of range [3] with length 2", nil, SourceGo},
		{"go goroutine dump", KindConsole, "", "goroutine 1 [running]:", nil, SourceGo},
		{"go panic with code stays go", KindConsole, "", "panic: [FW-RX-DISPOSED] signal used after dispose", nil, SourceGo},
		{"framework warning", KindConsole, "", "FW-APP-BLOCKING-HANDLER: await inside a handler", nil, SourceFramework},
		{"go println through wasm_exec", KindConsole, "", "hello from Go", wasmExec, SourceGo},
		{"slog text", KindConsole, "", "time=2026-01-02T03:04:05Z level=INFO msg=hi", nil, SourceGo},
		{"fwlog json", KindConsole, "", `{"time":"2026-01-02T03:04:05Z","level":"INFO"}`, nil, SourceGo},
		{"js console", KindConsole, "", "clicked", []Frame{{URL: "http://h/app.js"}}, SourceJS},
		{"js exception", KindException, "", "Uncaught TypeError: x is undefined", []Frame{{URL: "http://h/app.js"}}, SourceJS},
		{"exception through wasm", KindException, "", "Uncaught RuntimeError: unreachable", wasmFrame, SourceGo},
		{"rejection", KindRejection, "", "Uncaught (in promise) boom", nil, SourceJS},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Classify(tc.kind, tc.cdpSource, tc.text, tc.stack); got != tc.want {
				t.Errorf("Classify(%q, %q, %q) = %q, want %q", tc.kind, tc.cdpSource, tc.text, got, tc.want)
			}
		})
	}
}

func TestFindCode(t *testing.T) {
	tests := []struct{ in, want string }{
		{"FW-RPC-FORBIDDEN: no", "FW-RPC-FORBIDDEN"},
		{"warn [FW-APP-1X-Y] text", "FW-APP-1X-Y"},
		{"FW-ONLY", ""},
		{"no code", ""},
		{"xFW-A-B", ""},
	}
	for _, tc := range tests {
		if got := FindCode(tc.in); got != tc.want {
			t.Errorf("FindCode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsFailureText(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"panic: boom", true},
		{"fatal error: all goroutines are asleep", true},
		{"[fw] unhandled error (register app.WithOnError to handle it): [FW-CONC-PANIC] boom", true},
		{"FW-CONC-PANIC in effect", true},
		{"panic recovered quietly", false},
		{"go says hello", false},
		{"FW-APP-BLOCKING-HANDLER: await", false},
	}
	for _, tc := range tests {
		if got := IsFailureText(tc.in); got != tc.want {
			t.Errorf("IsFailureText(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
