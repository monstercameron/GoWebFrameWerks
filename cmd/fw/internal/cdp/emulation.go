package cdp

import "context"

// EmulationSetGeolocation overrides the page's position.
func (s *Session) EmulationSetGeolocation(ctx context.Context, latitude, longitude, accuracy float64) error {
	return s.Call(ctx, "Emulation.setGeolocationOverride", map[string]any{
		"latitude": latitude, "longitude": longitude, "accuracy": accuracy,
	}, nil)
}

// EmulationClearGeolocation removes the position override.
func (s *Session) EmulationClearGeolocation(ctx context.Context) error {
	return s.Call(ctx, "Emulation.clearGeolocationOverride", nil, nil)
}

// DeviceOrientationSetOverride emulates a device orientation, in degrees.
func (s *Session) DeviceOrientationSetOverride(ctx context.Context, alpha, beta, gamma float64) error {
	return s.Call(ctx, "DeviceOrientation.setDeviceOrientationOverride", map[string]any{
		"alpha": alpha, "beta": beta, "gamma": gamma,
	}, nil)
}

// DeviceOrientationClearOverride removes the device orientation override.
func (s *Session) DeviceOrientationClearOverride(ctx context.Context) error {
	return s.Call(ctx, "DeviceOrientation.clearDeviceOrientationOverride", nil, nil)
}

// SetPermission sets one permission for an origin on the browser session.
func (c *Client) SetPermission(ctx context.Context, origin, name, setting string) error {
	return c.Browser().Call(ctx, "Browser.setPermission", map[string]any{
		"permission": map[string]any{"name": name},
		"setting":    setting,
		"origin":     origin,
	}, nil)
}
