package mcpserver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// JSON-RPC 2.0 protocol error codes defined by spec §10.2.
const (
	CodeParseError             = -32700
	CodeInvalidRequest         = -32600
	CodeMethodNotFound         = -32601
	CodeInvalidParams          = -32602
	CodeInternalError          = -32603
	CodeLeaseRequired          = -32001
	CodeLeaseConflict          = -32002
	CodeDevServerOffline       = -32003
	CodeUnauthorized           = -32004
	CodeOptimisticLockConflict = -32005
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// ToolSuccess is the uniform success envelope inside MCP tools/call text content.
type ToolSuccess struct {
	OK       bool     `json:"ok"`
	Revision string   `json:"revision"`
	Data     any      `json:"data"`
	Warnings []string `json:"warnings"`
}

// ToolFailure is the uniform failure envelope inside MCP tools/call text content.
type ToolFailure struct {
	OK        bool           `json:"ok"`
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Retryable bool           `json:"retryable"`
	Hint      string         `json:"hint,omitempty"`
	Details   map[string]any `json:"details"`
}

type mcpToolCallResult struct {
	Content []mcpTextContent `json:"content"`
	IsError bool             `json:"isError,omitempty"`
}

type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func toolOK(revision string, data any, warnings ...string) mcpToolCallResult {
	if warnings == nil {
		warnings = []string{}
	}
	if data == nil {
		data = map[string]any{}
	}
	env := ToolSuccess{
		OK:       true,
		Revision: revision,
		Data:     data,
		Warnings: warnings,
	}
	b, _ := json.Marshal(env)
	return mcpToolCallResult{
		Content: []mcpTextContent{{Type: "text", Text: string(b)}},
	}
}

func toolErr(code, message, hint string, retryable bool, details map[string]any) mcpToolCallResult {
	if details == nil {
		details = map[string]any{}
	}
	env := ToolFailure{
		OK:        false,
		Code:      code,
		Message:   message,
		Retryable: retryable,
		Hint:      hint,
		Details:   details,
	}
	b, _ := json.Marshal(env)
	return mcpToolCallResult{
		IsError: true,
		Content: []mcpTextContent{{Type: "text", Text: string(b)}},
	}
}

func sha256Revision(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}
