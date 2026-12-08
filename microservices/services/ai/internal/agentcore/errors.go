package agentcore

import (
	"errors"
	"strings"
)

var (
	ErrNotFound            = errors.New("agent resource not found")
	ErrConflict            = errors.New("agent resource conflict")
	ErrValidation          = errors.New("invalid agent request")
	ErrDefinitionDisabled  = errors.New("agent definition is disabled")
	ErrNoPublishedVersion  = errors.New("agent has no published version")
	ErrIdempotencyConflict = errors.New("idempotency key belongs to another request")
	ErrLeaseLost           = errors.New("agent run lease lost")
	ErrCancelled           = errors.New("agent run cancelled")
	ErrMaxStepsExceeded    = errors.New("agent run exceeded max steps")
	ErrRunTimeout          = errors.New("agent run timeout exceeded")
	ErrToolNotFound        = errors.New("agent tool not found")
	ErrUnsafeTool          = errors.New("agent tool is not read-only")
)

// RecoverableToolError marks a deterministic input/validation/business error
// inside a tool so the Worker returns it as a structured JSON observation to
// the model (self-healing retry) instead of terminating the entire Run.
type RecoverableToolError struct {
	Code    string
	Message string
}

func NewRecoverableToolError(code, message string) error {
	c := strings.TrimSpace(code)
	if c == "" {
		c = "tool_recoverable_error"
	}
	m := strings.TrimSpace(message)
	if m == "" {
		m = c
	}
	return &RecoverableToolError{Code: c, Message: m}
}

func (e *RecoverableToolError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func AsRecoverableToolError(err error) (*RecoverableToolError, bool) {
	var target *RecoverableToolError
	if errors.As(err, &target) && target != nil {
		return target, true
	}
	return nil, false
}
