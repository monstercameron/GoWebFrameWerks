package mcpserver

import (
	"slices"
	"testing"
)

func TestStylesRequestFromArgs(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		want StylesRequest
		ok   bool
	}{
		{"ref with one property as a string", map[string]any{"ref": "e1", "properties": "color"}, StylesRequest{Ref: "e1", Properties: []string{"color"}}, true},
		{"owner and pseudo with colons", map[string]any{"ownerId": float64(4), "pseudo": []any{":hover", "focus-visible"}}, StylesRequest{OwnerID: 4, Pseudo: []string{"hover", "focus-visible"}}, true},
		{"no element", map[string]any{}, StylesRequest{}, false},
		{"two elements", map[string]any{"ref": "e1", "selector": "#a"}, StylesRequest{}, false},
		{"unknown pseudo", map[string]any{"selector": "#a", "pseudo": "visited"}, StylesRequest{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, problem := stylesRequestFromArgs(tc.args)
			if ok := problem == ""; ok != tc.ok {
				t.Fatalf("got problem %q, want ok %v", problem, tc.ok)
			}
			if !tc.ok {
				return
			}
			if got.Ref != tc.want.Ref || got.OwnerID != tc.want.OwnerID || !slices.Equal(got.Properties, tc.want.Properties) || !slices.Equal(got.Pseudo, tc.want.Pseudo) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
