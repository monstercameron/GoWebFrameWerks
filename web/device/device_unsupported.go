package device

import "errors"

// ErrUnsupportedType reports a file type that the browser cannot read or that is not safe to show.
var ErrUnsupportedType = errors.New("device: unsupported file type")
