package cdp

import (
	"context"
	"encoding/base64"
)

// FetchPattern is one entry of Fetch.enable's patterns.
type FetchPattern struct {
	URLPattern   string `json:"urlPattern"`
	RequestStage string `json:"requestStage"`
}

// FetchHeader is one header of a fulfilled response.
type FetchHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// FetchFulfill is the Fetch.fulfillRequest parameter set. Body is sent base64
// encoded, as the protocol requires.
type FetchFulfill struct {
	RequestID       string        `json:"requestId"`
	ResponseCode    int           `json:"responseCode"`
	ResponseHeaders []FetchHeader `json:"responseHeaders"`
	Body            []byte        `json:"body"`
}

// FetchEnable turns on request interception for patterns.
func (s *Session) FetchEnable(ctx context.Context, patterns []FetchPattern) error {
	return s.Call(ctx, "Fetch.enable", map[string]any{"patterns": patterns}, nil)
}

// FetchDisable turns request interception off; it also resumes paused requests.
func (s *Session) FetchDisable(ctx context.Context) error {
	return s.Call(ctx, "Fetch.disable", nil, nil)
}

// FetchContinueRequest lets a paused request go on to the network.
func (s *Session) FetchContinueRequest(ctx context.Context, requestID string) error {
	return s.Call(ctx, "Fetch.continueRequest", map[string]any{"requestId": requestID}, nil)
}

// FetchFailRequest fails a paused request with errorReason, such as "Failed".
func (s *Session) FetchFailRequest(ctx context.Context, requestID, errorReason string) error {
	return s.Call(ctx, "Fetch.failRequest", map[string]any{"requestId": requestID, "errorReason": errorReason}, nil)
}

// FetchFulfillRequest answers a paused request with a synthetic response.
func (s *Session) FetchFulfillRequest(ctx context.Context, f FetchFulfill) error {
	// The body is always sent as a string, even when empty: a null body is not
	// the same request to the browser, and headers are never null.
	headers := f.ResponseHeaders
	if headers == nil {
		headers = []FetchHeader{}
	}
	return s.Call(ctx, "Fetch.fulfillRequest", map[string]any{
		"requestId":       f.RequestID,
		"responseCode":    f.ResponseCode,
		"responseHeaders": headers,
		"body":            base64.StdEncoding.EncodeToString(f.Body),
	}, nil)
}
