package device

// OrientationReading represents a snapshot from the browser DeviceOrientationEvent API.
type OrientationReading struct {
	// Alpha is the rotation around the Z axis in degrees [0, 360).
	Alpha float64
	// Beta is the rotation around the X axis in degrees [-180, 180).
	Beta float64
	// Gamma is the rotation around the Y axis in degrees [-90, 90).
	Gamma float64
	// Absolute reports whether orientation data is provided relative to Earth's coordinate frame.
	Absolute bool
	// Supported reports whether the DeviceOrientationEvent API is available in the current environment.
	Supported bool
}

// MotionReading represents a snapshot from the browser DeviceMotionEvent API.
type MotionReading struct {
	// AccelX, AccelY, AccelZ report linear acceleration in m/s^2 (excluding gravity).
	AccelX float64
	AccelY float64
	AccelZ float64
	// GravityX, GravityY, GravityZ report acceleration including gravity in m/s^2.
	GravityX float64
	GravityY float64
	GravityZ float64
	// RotAlpha, RotBeta, RotGamma report rotation rate in degrees/second.
	RotAlpha float64
	RotBeta  float64
	RotGamma float64
	// IntervalMs is the sampling interval reported by the browser in milliseconds.
	IntervalMs float64
	// Supported reports whether the DeviceMotionEvent API is available in the current environment.
	Supported bool
}
