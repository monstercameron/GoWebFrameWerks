package builder

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// TestBugfixIssue11ExportIsolationHeaders covers #11 item 7: every host config
// that can carry headers emits COOP/COEP/CORP when security.crossOriginIsolation
// is on, and nothing isolation-related when it is off.
func TestBugfixIssue11ExportIsolationHeaders(t *testing.T) {
	targets := []string{"nginx", "caddy", "cloudflare", "netlify", "vercel", "s3"}
	modes := []struct {
		name string
		mode string
		coep string
	}{
		{name: "require-corp", mode: "require-corp", coep: "require-corp"},
		{name: "credentialless", mode: "credentialless", coep: "credentialless"},
		{name: "off", mode: "off", coep: ""},
	}
	for _, target := range targets {
		for _, m := range modes {
			t.Run(target+"/"+m.name, func(t *testing.T) {
				var cfg config.Config
				cfg.Security.CrossOriginIsolation = m.mode
				files, err := hostConfigFiles(ExportOptions{Target: target, Config: cfg})
				if err != nil {
					t.Fatalf("hostConfigFiles(%s): %v", target, err)
				}
				var combined strings.Builder
				for _, body := range files {
					combined.Write(body)
				}
				got := combined.String()
				if m.coep == "" {
					if strings.Contains(got, "Cross-Origin-") {
						t.Fatalf("isolation off: %s config carries Cross-Origin headers", target)
					}
					return
				}
				for _, want := range []string{
					"Cross-Origin-Opener-Policy",
					"Cross-Origin-Embedder-Policy",
					"Cross-Origin-Resource-Policy",
					m.coep,
				} {
					if !strings.Contains(got, want) {
						t.Fatalf("%s config missing %q", target, want)
					}
				}
			})
		}
	}
}

// TestBugfixIssue11ExportVercelStaysValidJSON checks the isolation entry keeps
// vercel.json parseable, since a stray comma would break the whole deploy.
func TestBugfixIssue11ExportVercelStaysValidJSON(t *testing.T) {
	var cfg config.Config
	cfg.Security.CrossOriginIsolation = "require-corp"
	files, err := hostConfigFiles(ExportOptions{Target: "vercel", Config: cfg})
	if err != nil {
		t.Fatalf("hostConfigFiles: %v", err)
	}
	var doc struct {
		Headers []struct {
			Source string `json:"source"`
		} `json:"headers"`
	}
	if err := json.Unmarshal(files["vercel.json"], &doc); err != nil {
		t.Fatalf("vercel.json is not valid JSON: %v", err)
	}
	if len(doc.Headers) < 2 || doc.Headers[0].Source != "/(.*)" || doc.Headers[1].Source != "/_fw/assets/(.*)\\.wasm" {
		t.Fatalf("vercel headers = %+v, want the isolation entry before the asset entry", doc.Headers)
	}
}

// TestBugfixIssue11ExportS3Plan checks the S3 upload plan records the headers
// the uploader must set on objects, since S3 has no per-response config.
func TestBugfixIssue11ExportS3Plan(t *testing.T) {
	var cfg config.Config
	cfg.Security.CrossOriginIsolation = "require-corp"
	files, err := hostConfigFiles(ExportOptions{Target: "s3", Config: cfg})
	if err != nil {
		t.Fatalf("hostConfigFiles: %v", err)
	}
	var plan struct {
		CrossOriginHeaders map[string]string `json:"crossOriginHeaders"`
	}
	if err := json.Unmarshal(files["upload-plan.json"], &plan); err != nil {
		t.Fatalf("upload-plan.json: %v", err)
	}
	if got := plan.CrossOriginHeaders["Cross-Origin-Embedder-Policy"]; got != "require-corp" {
		t.Fatalf("COEP in plan = %q, want require-corp", got)
	}
}
