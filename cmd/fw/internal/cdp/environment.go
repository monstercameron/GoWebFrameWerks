package cdp

import (
	"context"
	"strconv"
)

// Network condition presets of Environment.Network. The empty string and
// NetworkOnline both mean no emulation.
const (
	NetworkOnline  = "online"
	NetworkOffline = "offline"
	NetworkSlow3G  = "slow-3g"
	NetworkFast3G  = "fast-3g"
	NetworkSlow4G  = "slow-4g"
	NetworkFast4G  = "fast-4g"
)

// networkProfile is the parameter set of Network.emulateNetworkConditions:
// latency in milliseconds and throughput in bytes per second, -1 for unlimited.
type networkProfile struct {
	offline              bool
	latency, down, upped float64
}

// networkProfiles carry the numbers DevTools uses for its own presets.
var networkProfiles = map[string]networkProfile{
	NetworkOnline:  {down: -1, upped: -1},
	NetworkOffline: {offline: true, down: -1, upped: -1},
	NetworkSlow3G:  {latency: 2000, down: 50_000, upped: 50_000},
	NetworkFast3G:  {latency: 562.5, down: 180_000, upped: 84_375},
	NetworkSlow4G:  {latency: 562.5, down: 180_000, upped: 84_375},
	NetworkFast4G:  {latency: 165, down: 1_012_500, upped: 168_750},
}

// NetworkKnown reports whether name is a network preset ApplyEnvironment accepts.
func NetworkKnown(name string) bool {
	_, ok := networkProfiles[name]
	return ok || name == ""
}

// Environment is the complete emulated environment of a page. The zero value is
// the browser's own environment, with nothing overridden.
type Environment struct {
	// Width and Height set the viewport in CSS pixels; 0 keeps the window's size.
	Width, Height int
	// DeviceScaleFactor is the device pixel ratio; 0 keeps the browser's.
	DeviceScaleFactor float64
	// Mobile lays the page out as a phone does, honouring the viewport meta tag.
	Mobile bool
	// Touch turns on touch event support and a coarse pointer.
	Touch bool
	// ColorScheme is "light", "dark" or "".
	ColorScheme string
	// Contrast is "more", "less", "no-preference" or "".
	Contrast string
	// ReducedMotion turns on prefers-reduced-motion: reduce.
	ReducedMotion bool
	// ForcedColors turns on forced-colors: active.
	ForcedColors bool
	// Locale is a BCP 47 tag such as "ar-EG". It changes Intl formatting,
	// navigator.language and the Accept-Language header.
	Locale string
	// Timezone is an IANA zone such as "Asia/Tokyo".
	Timezone string
	// CPUThrottle slows the CPU by this factor; 0 and 1 mean full speed.
	CPUThrottle float64
	// Network is one of the Network presets.
	Network string
	// VisionDeficiency is a value of Emulation.setEmulatedVisionDeficiency such
	// as "protanopia" or "blurredVision", or "".
	VisionDeficiency string
}

func (e Environment) metrics() (width, height int, scale float64, mobile bool) {
	return e.Width, e.Height, e.DeviceScaleFactor, e.Mobile
}

// mediaFeatures lists the overridden CSS media features. Emulation.setEmulatedMedia
// replaces the whole set, so an empty list removes every override.
func (e Environment) mediaFeatures() []map[string]string {
	features := []map[string]string{}
	add := func(name, value string) {
		if value != "" {
			features = append(features, map[string]string{"name": name, "value": value})
		}
	}
	add("prefers-color-scheme", e.ColorScheme)
	add("prefers-contrast", e.Contrast)
	if e.ReducedMotion {
		add("prefers-reduced-motion", "reduce")
	}
	if e.ForcedColors {
		add("forced-colors", "active")
	}
	return features
}

func (e Environment) sameMedia(o Environment) bool {
	return e.ColorScheme == o.ColorScheme && e.Contrast == o.Contrast &&
		e.ReducedMotion == o.ReducedMotion && e.ForcedColors == o.ForcedColors
}

// ApplyEnvironment moves a page from the environment from to the environment to,
// calling the protocol only for what differs. A field that returns to its zero
// value removes the override, so nothing of from is left behind. The Network
// domain must be enabled before a network preset is applied.
func (s *Session) ApplyEnvironment(ctx context.Context, from, to Environment) error {
	type call struct {
		method string
		params map[string]any
	}
	var calls []call
	add := func(method string, params map[string]any) { calls = append(calls, call{method, params}) }

	fw, fh, fs, fm := from.metrics()
	if w, h, scale, mobile := to.metrics(); w != fw || h != fh || scale != fs || mobile != fm {
		if w == 0 && h == 0 && scale == 0 && !mobile {
			add("Emulation.clearDeviceMetricsOverride", nil)
		} else {
			add("Emulation.setDeviceMetricsOverride", map[string]any{"width": w, "height": h, "deviceScaleFactor": scale, "mobile": mobile})
		}
	}
	if to.Touch != from.Touch {
		params := map[string]any{"enabled": to.Touch}
		if to.Touch {
			params["maxTouchPoints"] = 5
		}
		add("Emulation.setTouchEmulationEnabled", params)
	}
	if !to.sameMedia(from) {
		add("Emulation.setEmulatedMedia", map[string]any{"features": to.mediaFeatures()})
	}
	if to.Locale != from.Locale {
		add("Emulation.setLocaleOverride", map[string]any{"locale": to.Locale})
		// The locale override only changes ICU. navigator.language and
		// Accept-Language follow the user agent override; an empty user agent
		// keeps the browser's own.
		add("Emulation.setUserAgentOverride", map[string]any{"userAgent": "", "acceptLanguage": to.Locale})
	}
	if to.Timezone != from.Timezone {
		add("Emulation.setTimezoneOverride", map[string]any{"timezoneId": to.Timezone})
	}
	if to.CPUThrottle != from.CPUThrottle {
		rate := to.CPUThrottle
		if rate < 1 {
			rate = 1
		}
		add("Emulation.setCPUThrottlingRate", map[string]any{"rate": rate})
	}
	if to.Network != from.Network {
		name := to.Network
		if name == "" {
			name = NetworkOnline
		}
		p, ok := networkProfiles[name]
		if !ok {
			return newError(CodeProtocol, "unknown network preset "+strconv.Quote(name), nil)
		}
		add("Network.emulateNetworkConditions", map[string]any{"offline": p.offline, "latency": p.latency, "downloadThroughput": p.down, "uploadThroughput": p.upped})
	}
	if to.VisionDeficiency != from.VisionDeficiency {
		kind := to.VisionDeficiency
		if kind == "" {
			kind = "none"
		}
		add("Emulation.setEmulatedVisionDeficiency", map[string]any{"type": kind})
	}
	for _, c := range calls {
		var params any
		if c.params != nil {
			params = c.params
		}
		if err := s.Call(ctx, c.method, params, nil); err != nil {
			return err
		}
	}
	return nil
}
