package rpc

// HeaderFWRequestID is the HTTP header carrying a caller-supplied or
// framework-assigned RPC request identifier.
const HeaderFWRequestID = "X-FW-Request-ID"

const (
	allowedCORSHeadersValue = "Content-Type, Authorization, Accept, Last-Event-ID, " + HeaderFWBuild + ", " + HeaderFWCorrelationID + ", " + HeaderFWRequestID
	exposedCORSHeadersValue = HeaderFWBuild + ", " + HeaderFWReloadMax + ", " + HeaderRevalidateTags + ", " + HeaderFWRequestID + ", Retry-After"
)

// AllowedCORSHeaders returns the HTTP request headers sent by RPC clients or
// commonly paired with cross-origin RPC calls (such as Authorization). Each
// call returns a fresh slice copy.
func AllowedCORSHeaders() []string {
	return []string{
		"Content-Type",
		"Authorization",
		"Accept",
		"Last-Event-ID",
		HeaderFWBuild,
		HeaderFWCorrelationID,
		HeaderFWRequestID,
	}
}

// ExposedCORSHeaders returns the HTTP response headers that browsers may read
// from cross-origin RPC responses. Each call returns a fresh slice copy.
func ExposedCORSHeaders() []string {
	return []string{
		HeaderFWBuild,
		HeaderFWReloadMax,
		HeaderRevalidateTags,
		HeaderFWRequestID,
		"Retry-After",
	}
}
