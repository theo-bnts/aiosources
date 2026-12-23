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

// SecretInUseError names the setting that still needs a secret. It matches
// ErrConflict like any other refused change.
type SecretInUseError struct{ UsedBy string }

func (e *SecretInUseError) Error() string {
	return "This secret is still used by " + e.UsedBy + ". Remove it there before deleting it."
}

func (e *SecretInUseError) Unwrap() error { return ErrConflict }
