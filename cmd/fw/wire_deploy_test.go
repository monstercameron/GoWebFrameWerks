package main

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestCheckWireDeployment(t *testing.T) {
	tests := []struct {
		name, document, report string
		want                   error
	}{
		{"in-app", `{"drainDelay":"3s"}`, `{"source":"json","unresolvedSecrets":0}`, nil},
		{"gateway", `{"gateway":{}}`, `{"source":"default","unresolvedSecrets":0,"gateway":{"hosts":1}}`, nil},
		{"gateway with drain delay", `{}`, `{"source":"json","unresolvedSecrets":0,"gateway":{"hosts":1}}`, errWireMixed},
		{"gateway with secrets", `{}`, `{"source":"default","unresolvedSecrets":1,"gateway":{"hosts":1}}`, errWireMixed},
		{"development MCP target", `{"gateway":{"hosts":{"a":{"readyURL":"http://127.0.0.1:8080\/_fw\/mcp"}}}}`, `{"source":"default","gateway":{"hosts":1}}`, errWireDevMCP},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkWireDeployment([]byte(tc.document), json.RawMessage(tc.report)); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
