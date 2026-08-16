package internal

import "fmt"

// FieldError describes a single failed field-level validation.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// APIError is the canonical application error. It carries an HTTP status, a
// stable business error code, a human-readable message and optional field
// validation details that are surfaced to the client verbatim.
type APIError struct {
	Status  int          `json:"-"`
	Code    int          `json:"code"`
	Message string       `json:"message"`
	Fields  []FieldError `json:"errors,omitempty"`
}

func (e *APIError) Error() string {
	if len(e.Fields) > 0 {
		return fmt.Sprintf("%s: %v", e.Message, e.Fields)
	}
	return e.Message
}

// Constructors for the error families used across the service.
func BadRequest(msg string) *APIError {
	return &APIError{Status: 400, Code: 40000, Message: msg}
}

func ValidationError(fields []FieldError) *APIError {
	return &APIError{Status: 400, Code: 40001, Message: "validation failed", Fields: fields}
}

func NotFound(what, id string) *APIError {
	return &APIError{Status: 404, Code: 40400, Message: fmt.Sprintf("%s not found: %s", what, id)}
}

func Conflict(msg string) *APIError {
	return &APIError{Status: 409, Code: 40900, Message: msg}
}

func Forbidden(msg string) *APIError {
	return &APIError{Status: 403, Code: 40300, Message: msg}
}

func Internal(msg string) *APIError {
	return &APIError{Status: 500, Code: 50000, Message: msg}
}

// Errf wraps a non-API error into an Internal APIError.
func Errf(format string, a ...any) *APIError {
	return Internal(fmt.Sprintf(format, a...))
}
