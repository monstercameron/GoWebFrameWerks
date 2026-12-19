package app

type errorCoder interface {
	FWCode() string
}

type singleErrorUnwrapper interface {
	Unwrap() error
}

type multiErrorUnwrapper interface {
	Unwrap() []error
}

// CodeOf extracts the first canonical FW-* or custom application error code
// found in err's unwrap chain.
func CodeOf(err error) string {
	var found string
	walkErrorCodeChain(err, func(code string) bool {
		found = code
		return true
	})
	return found
}

// IsCode reports whether any error in err's unwrap chain carries code.
func IsCode(err error, code string) bool {
	if err == nil || code == "" {
		return false
	}
	matched := false
	walkErrorCodeChain(err, func(c string) bool {
		if c == code {
			matched = true
			return true
		}
		return false
	})
	return matched
}

func walkErrorCodeChain(err error, visit func(code string) bool) bool {
	if err == nil {
		return false
	}
	if c, ok := err.(errorCoder); ok {
		if code := c.FWCode(); code != "" && visit(code) {
			return true
		}
	}
	switch u := err.(type) {
	case singleErrorUnwrapper:
		return walkErrorCodeChain(u.Unwrap(), visit)
	case multiErrorUnwrapper:
		for _, sub := range u.Unwrap() {
			if walkErrorCodeChain(sub, visit) {
				return true
			}
		}
	}
	return false
}
