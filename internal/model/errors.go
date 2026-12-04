package model

// ValidationError carries a safe, user-facing validation failure message while
// still matching ErrInvalid via errors.Is.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

func (e *ValidationError) Unwrap() error { return ErrInvalid }

// NewValidationError wraps a safe user-facing validation message.
func NewValidationError(message string) error {
	return &ValidationError{Message: message}
}
