package devserver

import (
	"net/http"
	"slices"
	"strings"
)

const (
	cspHeader           = "Content-Security-Policy"
	cspReportOnlyHeader = "Content-Security-Policy-Report-Only"

	// devOptOutHeader is the response header with which an app keeps fw dev away
	// from a page: with the value "off" the page gets no dev client and no change to
	// its policy. The proxy passes the header on, so that the response in dev is the
	// one production sends.
	devOptOutHeader = "X-FW-Dev"
)

// devToolingRefused reports whether an HTML response must be left as the app sent
// it: the app opted out with devOptOutHeader, or one of its enforced policies has
// a sandbox directive. A sandboxed page is content the app does not trust, which
// must get neither the dev session token nor a way to the dev server.
func devToolingRefused(h http.Header) bool {
	if strings.EqualFold(strings.TrimSpace(h.Get(devOptOutHeader)), "off") {
		return true
	}
	for _, policy := range cspPolicies(h.Values(cspHeader)) {
		if cspDirective(strings.Split(policy, ";"), "sandbox") >= 0 {
			return true
		}
	}
	return false
}

// applyDevCSP lets the dev client connect to the dev server under the policies of
// an HTML response that carries the dev tags. Every policy the app sent is kept
// and gains only connect sources, report-only ones too, since they would report
// the dev client otherwise. A response without a policy gets the default strict
// one when strictCSP is set. A non-empty styleNonce adds 'nonce-<styleNonce>' to
// the style-src of that default. When csrStyleInline is true (ssrMode "csr" and
// no styleNonce), style-src includes 'unsafe-inline' so styles injected by the
// css package in the browser apply without a server nonce.
func applyDevCSP(h http.Header, devHost string, strictCSP bool, styleNonce string, csrStyleInline bool) {
	sources := []string{"ws://127.0.0.1:*", "ws://localhost:*"}
	if devHost != "" {
		sources = []string{"'self'", "ws://" + devHost, "http://" + devHost, "ws://localhost:*", "ws://127.0.0.1:*"}
	}
	if strictCSP && len(cspPolicies(h.Values(cspHeader))) == 0 {
		styleSrc := "'self'"
		if styleNonce != "" {
			styleSrc += " 'nonce-" + styleNonce + "'"
		} else if csrStyleInline {
			styleSrc += " 'unsafe-inline'"
		}
		h.Set(cspHeader, "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src "+styleSrc+
			"; connect-src "+strings.Join(sources, " ")+"; worker-src 'self'; object-src 'none'; base-uri 'self'")
	}
	for _, name := range []string{cspHeader, cspReportOnlyHeader} {
		values := h.Values(name)
		for i, value := range values {
			policies := strings.Split(value, ",")
			for j, policy := range policies {
				policies[j] = allowConnect(policy, sources)
			}
			values[i] = strings.Join(policies, ",")
		}
	}
}

// cspPolicies returns the policies of a header. Each header value may hold
// several, separated by commas, and a page must satisfy all of them.
func cspPolicies(values []string) []string {
	var policies []string
	for _, value := range values {
		for policy := range strings.SplitSeq(value, ",") {
			if strings.TrimSpace(policy) != "" {
				policies = append(policies, policy)
			}
		}
	}
	return policies
}

// cspDirective returns the index of the first directive called name, or -1.
// Browsers ignore a directive that repeats an earlier name.
func cspDirective(directives []string, name string) int {
	return slices.IndexFunc(directives, func(d string) bool {
		fields := strings.Fields(d)
		return len(fields) > 0 && strings.EqualFold(fields[0], name)
	})
}

// allowConnect adds sources to the connections that one policy allows, and
// changes nothing else in it. A policy without connect-src takes connections from
// default-src, so the new connect-src starts with what that allowed. A policy
// with neither already allows every connection.
func allowConnect(policy string, sources []string) string {
	directives := strings.Split(policy, ";")
	if i := cspDirective(directives, "connect-src"); i >= 0 {
		fields := strings.Fields(directives[i])
		lead := directives[i][:strings.Index(directives[i], fields[0])]
		directives[i] = lead + fields[0] + " " + strings.Join(addSources(fields[1:], sources), " ")
		return strings.Join(directives, ";")
	}
	i := cspDirective(directives, "default-src")
	if i < 0 {
		return policy
	}
	// Quoted sources other than 'self' are about scripts and styles, and browsers
	// warn about them in connect-src.
	allowed := slices.DeleteFunc(strings.Fields(directives[i])[1:], func(src string) bool {
		return strings.HasPrefix(src, "'") && !strings.EqualFold(src, "'self'")
	})
	return strings.TrimRight(policy, "; \t") + "; connect-src " + strings.Join(addSources(allowed, sources), " ")
}

// addSources returns list with the sources it lacks. 'none' goes, because it only
// counts when it stands alone.
func addSources(list, sources []string) []string {
	out := make([]string, 0, len(list)+len(sources))
	for _, src := range slices.Concat(list, sources) {
		if !strings.EqualFold(src, "'none'") && !slices.Contains(out, src) {
			out = append(out, src)
		}
	}
	return out
}
