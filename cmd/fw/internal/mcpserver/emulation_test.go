package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEmulationChangeApply(t *testing.T) {
	base := EmulationState{Width: 800, Height: 600, ColorScheme: "dark", Locale: "de-DE"}
	for _, tc := range []struct {
		name    string
		change  EmulationChange
		want    EmulationState
		wantErr string
	}{
		{"nothing", EmulationChange{}, base, ""},
		{"width picks a height", EmulationChange{Width: ptr(375)},
			EmulationState{Width: 375, Height: 812, ColorScheme: "dark", Locale: "de-DE"}, ""},
		{"none removes", EmulationChange{ColorScheme: ptr("none"), Locale: ptr("")},
			EmulationState{Width: 800, Height: 600}, ""},
		{"zero width removes the viewport", EmulationChange{Width: ptr(0)},
			EmulationState{ColorScheme: "dark", Locale: "de-DE"}, ""},
		{"online and full speed are no override", EmulationChange{Network: ptr("online"), CPUThrottle: ptr(1.0)}, base, ""},
		{"bad color scheme", EmulationChange{ColorScheme: ptr("sepia")}, base, "colorScheme"},
		{"bad network", EmulationChange{Network: ptr("dial-up")}, base, "network"},
		{"bad locale", EmulationChange{Locale: ptr("en US;q=1")}, base, "locale"},
		{"bad width", EmulationChange{Width: ptr(-1)}, base, "width"},
		{"bad scale", EmulationChange{DeviceScaleFactor: ptr(50.0)}, base, "deviceScaleFactor"},
		{"bad throttle", EmulationChange{CPUThrottle: ptr(0.5)}, base, "cpuThrottle"},
		{"bad vision", EmulationChange{VisionDeficiency: ptr("x")}, base, "visionDeficiency"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.change.Apply(base)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got error %v, want one naming %s", err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestParseMatrixRequest(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    string
		cells   int
		first   string
		wantErr string
	}{
		{"defaults are the AGENTS.md set", `{}`, 48, `{"locale":"en-US","reducedMotion":false,"theme":"light","width":375}`, ""},
		{"only the axes given vary", `{"axes":{"width":[375,768],"theme":["dark"]}}`, 2, `{"theme":"dark","width":375}`, ""},
		{"unknown axis", `{"axes":{"font":[1]}}`, 0, "", "unknown axis"},
		{"empty axis", `{"axes":{"width":[]}}`, 0, "", "no values"},
		{"wrong type", `{"axes":{"width":["wide"]}}`, 0, "", "wrong type"},
		{"bad theme", `{"axes":{"theme":["neon"]}}`, 0, "", "theme values"},
		{"bad value", `{"axes":{"locale":["en_US"]}}`, 0, "", "locale"},
		{"bad check", `{"checks":["bogus"]}`, 0, "", "checks are"},
		{"bad timeout", `{"timeoutMs":500000}`, 0, "", "timeoutMs"},
		{"too many cells", `{"axes":{"width":[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15],"locale":["a","b","c","d","e","f","g","h","i","j","k","l","m","n"]}}`, 0, "", "more than"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var args map[string]any
			if err := json.Unmarshal([]byte(tc.args), &args); err != nil {
				t.Fatal(err)
			}
			req, err := ParseMatrixRequest(args)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got error %v, want one containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			cells, err := req.Cells()
			if err != nil {
				t.Fatal(err)
			}
			first, err := json.Marshal(cells[0])
			if err != nil {
				t.Fatal(err)
			}
			if len(cells) != tc.cells || string(first) != tc.first {
				t.Errorf("got %d cells starting %s, want %d starting %s", len(cells), first, tc.cells, tc.first)
			}
		})
	}
}
