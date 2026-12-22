package validate

import (
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Schema holds an ordered set of typed validation Rules for T.
type Schema[T any] struct {
	rules []Rule[T]
}

// NewSchema constructs a Schema[T] from the given rules.
func NewSchema[T any](rules ...Rule[T]) *Schema[T] {
	cp := make([]Rule[T], len(rules))
	copy(cp, rules)
	return &Schema[T]{rules: cp}
}

// Validate runs all rules against v and returns any field errors.
func (s *Schema[T]) Validate(v T) Errors {
	if s == nil || len(s.rules) == 0 {
		return nil
	}
	var initByName map[string]func(T) string
	for _, r := range s.rules {
		if r.validateCross != nil {
			initByName = make(map[string]func(T) string, len(s.rules))
			for _, rr := range s.rules {
				if rr.name != "" && rr.initialString != nil {
					if _, exists := initByName[rr.name]; !exists {
						initByName[rr.name] = rr.initialString
					}
				}
			}
			break
		}
	}
	lookup := func(field string) string {
		if fn := initByName[field]; fn != nil {
			return fn(v)
		}
		return ""
	}

	var errs Errors
	for _, r := range s.rules {
		if r.name == "" {
			continue
		}
		if _, exists := errs[r.name]; exists {
			continue
		}
		var msg string
		if r.validateTyped != nil {
			msg = r.validateTyped(v)
		} else if r.validateCross != nil {
			msg = r.validateCross(lookup(r.name), lookup)
		}
		if msg != "" {
			if errs == nil {
				errs = make(Errors)
			}
			errs[r.name] = msg
		}
	}
	return errs
}

type fieldState struct {
	value   *rx.Signal[string]
	err     *rx.Signal[string]
	touched *rx.Signal[bool]
	initial string
	dirty   bool
	// syncErr is the last schema error, serverErr the last ApplyRPCError message
	// and asyncErr the last async-rule result. All three are written only while
	// Form.opMu is held. err shows the first non-empty of them, so Validate never
	// erases an async error.
	syncErr   string
	serverErr string
	asyncErr  string
}

// shownErrorLocked returns the error message a field displays. Callers hold
// Form.mu or Form.opMu.
func shownErrorLocked(fs *fieldState) string {
	switch {
	case fs.syncErr != "":
		return fs.syncErr
	case fs.serverErr != "":
		return fs.serverErr
	default:
		return fs.asyncErr
	}
}

type crossRule struct {
	field string
	fn    func(value string, lookup func(other string) string) string
}
