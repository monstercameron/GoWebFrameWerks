package cdp

import "context"

// Cookie is one cookie as Network.getCookies reports it.
type Cookie struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Domain   string `json:"domain"`
	Path     string `json:"path"`
	HTTPOnly bool   `json:"httpOnly"`
	Secure   bool   `json:"secure"`
}

// ResponseBody is the body Network.getResponseBody returned.
type ResponseBody struct {
	Body          string `json:"body"`
	Base64Encoded bool   `json:"base64Encoded"`
}

// NetworkEmulateConditions sets offline, latency (ms) and throughput (bytes per
// second, -1 for none) on the session's network.
func (s *Session) NetworkEmulateConditions(ctx context.Context, offline bool, latency, download, upload int) error {
	return s.Call(ctx, "Network.emulateNetworkConditions", map[string]any{
		"offline": offline, "latency": latency, "downloadThroughput": download, "uploadThroughput": upload,
	}, nil)
}

// NetworkGetCookies lists the cookies of the page.
func (s *Session) NetworkGetCookies(ctx context.Context) ([]Cookie, error) {
	var out struct {
		Cookies []Cookie `json:"cookies"`
	}
	if err := s.Call(ctx, "Network.getCookies", nil, &out); err != nil {
		return nil, err
	}
	return out.Cookies, nil
}

// NetworkDeleteCookie deletes the cookie with name, domain and path.
func (s *Session) NetworkDeleteCookie(ctx context.Context, name, domain, path string) error {
	return s.Call(ctx, "Network.deleteCookies", map[string]any{"name": name, "domain": domain, "path": path}, nil)
}

// NetworkGetResponseBody returns the body of a finished request.
func (s *Session) NetworkGetResponseBody(ctx context.Context, requestID string) (ResponseBody, error) {
	var out ResponseBody
	if err := s.Call(ctx, "Network.getResponseBody", map[string]any{"requestId": requestID}, &out); err != nil {
		return ResponseBody{}, err
	}
	return out, nil
}
