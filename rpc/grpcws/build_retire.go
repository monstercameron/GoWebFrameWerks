package grpcws

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/buildskew"
)

const (
	// MetadataFWBuild is the OPEN metadata key and trailer key that carries a
	// build identifier. Clients send their build on every OPEN; a server that
	// retires a call returns its current build in the same key.
	MetadataFWBuild = "fw-build"
	// MetadataFWReloadRequired is the trailer key a server sets on a terminal
	// FailedPrecondition to say that the client build is retired and the page
	// must reload. Ordinary FailedPrecondition statuses never carry it.
	MetadataFWReloadRequired = "fw-reload-required"
)

// ReloadRequiredError is returned by calls the server ended because the client
// build is retired. It wraps the terminal *Status, so FromError and errors.As
// to *Status still work. No request of the call is replayed after it.
type ReloadRequiredError struct {
	// ClientBuild is the build this client sent, when known.
	ClientBuild string
	// ServerBuild is the build the client must reload into.
	ServerBuild string
	// Status is the terminal FailedPrecondition status from the server.
	Status *Status
}

// Error implements error.
func (e *ReloadRequiredError) Error() string {
	if e == nil {
		return "grpcws: reload required"
	}
	msg := "grpcws: client build is retired; reload required"
	if e.ServerBuild != "" {
		msg += " (server build " + e.ServerBuild + ")"
	}
	return msg
}

// Unwrap returns the terminal status so errors.As(err, **Status) keeps working.
func (e *ReloadRequiredError) Unwrap() error {
	if e == nil || e.Status == nil {
		return nil
	}
	return e.Status
}

// reloadRequiredFrom returns the typed error for a terminal status that carries
// the reload-required trailer, or nil for any other status.
func reloadRequiredFrom(tp TrailersPayload, clientBuild string) *ReloadRequiredError {
	if tp.Code != FailedPrecondition || firstValue(tp.Trailers, MetadataFWReloadRequired) == "" {
		return nil
	}
	return &ReloadRequiredError{
		ClientBuild: clientBuild,
		ServerBuild: firstValue(tp.Trailers, MetadataFWBuild),
		Status:      &Status{Code: tp.Code, Message: tp.Message, Trailers: tp.Trailers},
	}
}

func firstValue(md Metadata, key string) string {
	vals := md.Get(key)
	if len(vals) == 0 {
		return ""
	}
	return strings.TrimSpace(vals[0])
}

// noteReloadRequired records that e ended a call. The client stops reconnecting
// and refuses new OPENs, and the first time each target build is seen the
// update is announced on the build-skew hub of the call's context, which is
// what app.EnableUpdatePrompt and rpc.OnBuildUpdate subscribe to.
func (c *Client) noteReloadRequired(s *clientStream, e *ReloadRequiredError) {
	c.mu.Lock()
	c.retired = e
	if c.prompted == nil {
		c.prompted = make(map[string]struct{})
	}
	_, seen := c.prompted[e.ServerBuild]
	c.prompted[e.ServerBuild] = struct{}{}
	c.mu.Unlock()
	if seen {
		return
	}
	buildskew.HubFromContext(s.ctx).Notify(buildskew.Info{
		ClientBuild: e.ClientBuild,
		ServerBuild: e.ServerBuild,
		Required:    true,
		StatusCode:  426,
	})
}

func (c *Client) retiredErr() *ReloadRequiredError {
	c.mu.Lock()
	e := c.retired
	c.mu.Unlock()
	return e
}

// buildVersion returns the build sent on OPEN: the configured one, else the
// page's own build on js/wasm.
func (c *Client) buildVersion() string {
	if v := strings.TrimSpace(c.cfg.buildVersion); v != "" {
		return v
	}
	return defaultClientBuild()
}
