package protocol

import "errors"

// AsError preserves protocol failures and wraps unexpected internal errors.
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return Fail("INTERNAL_ERROR", err.Error())
}
