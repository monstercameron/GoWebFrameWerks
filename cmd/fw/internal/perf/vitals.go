package perf

// VitalsScript runs in every document of a managed browser before the app's own
// code, so the Web Vitals observers see the first paint and every interaction.
// window.__fwVitals() returns the current values as JSON.
const VitalsScript = `(() => {
  if (window.__fwVitals) return;
  let lcp = null, fcp = null, cls = 0, session = 0, first = 0, last = 0;
  const interactions = new Map();
  const watch = (type, fn, extra) => {
    try {
      const o = new PerformanceObserver((l) => l.getEntries().forEach(fn));
      o.observe(Object.assign({type: type, buffered: true}, extra));
      return () => o.takeRecords().forEach(fn);
    } catch (_) { return () => {}; }
  };
  const flush = [
    watch("largest-contentful-paint", (e) => { lcp = e.startTime; }),
    watch("paint", (e) => { if (e.name === "first-contentful-paint") fcp = e.startTime; }),
    watch("layout-shift", (e) => {
      if (e.hadRecentInput) return;
      if (session && e.startTime - last < 1000 && e.startTime - first < 5000) session += e.value;
      else { session = e.value; first = e.startTime; }
      last = e.startTime;
      cls = Math.max(cls, session);
    }),
    watch("event", (e) => {
      if (!e.interactionId) return;
      interactions.set(e.interactionId, Math.max(e.duration, interactions.get(e.interactionId) || 0));
    }, {durationThreshold: 16}),
  ];
  window.__fwVitals = () => {
    flush.forEach((f) => f());
    const durations = Array.from(interactions.values()).sort((a, b) => b - a);
    const inp = durations.length ? durations[Math.min(durations.length - 1, Math.floor(durations.length / 50))] : null;
    const nav = performance.getEntriesByType("navigation")[0];
    return JSON.stringify({url: location.href, lcpMs: lcp, fcpMs: fcp, cls: cls, inpMs: inp,
      interactions: durations.length, ttfbMs: nav ? nav.responseStart : null});
  };
})()`

// VitalsReadScript returns the vitals JSON, or null in a document that was
// loaded without the collector.
const VitalsReadScript = `window.__fwVitals ? window.__fwVitals() : null`

// WebVitals are the page's loading and responsiveness figures. A nil field has
// not been observed: INP needs a trusted interaction, for example by fw_drive.
type WebVitals struct {
	URL    string   `json:"url,omitempty"`
	LCPMs  *float64 `json:"lcpMs"`
	FCPMs  *float64 `json:"fcpMs"`
	TTFBMs *float64 `json:"ttfbMs"`
	CLS    float64  `json:"cls"`
	INPMs  *float64 `json:"inpMs"`
	// Interactions counts interactions that took 16 ms or more.
	Interactions int `json:"interactions"`
}

// Metrics is the answer of fw_metrics.
type Metrics struct {
	SessionID string    `json:"sessionId,omitempty"`
	WebVitals WebVitals `json:"webVitals"`
	// Runtime holds the Performance.getMetrics values by their protocol names.
	// Durations are in seconds, sizes in bytes.
	Runtime map[string]float64 `json:"runtime"`
}
