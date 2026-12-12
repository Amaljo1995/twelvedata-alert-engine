// Package apperr marks errors caused by bad client input, so handlers can
// answer 400 with the message and treat everything else as a server fault.
package apperr

import (
	"errors"
	"fmt"
)

type validationError struct{ msg string }

func (e *validationError) Error() string { return e.msg }

// Invalid returns a client-input error whose message is safe to return in a 400.
func Invalid(format string, args ...any) error {
	return &validationError{msg: fmt.Sprintf(format, args...)}
}

// IsValidation reports whether err (or anything it wraps) came from Invalid.
func IsValidation(err error) bool {
	var ve *validationError
	return errors.As(err, &ve)
}
