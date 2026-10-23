package response

import "errors"

const (
	CodeBadRequest    = "BAD_REQUEST"
	CodeNotFound      = "NOT_FOUND"
	CodeConflict      = "CONFLICT"
	CodeInvalidOrder  = "INVALID_ORDER"
	CodeRateLimited   = "RATE_LIMITED"
	CodeTradingPaused = "TRADING_PAUSED"
	CodeInternal      = "INTERNAL"
)

type Envelope struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

type Error struct {
	code    string
	message string
}

func New(code, message string) *Error {
	return &Error{code: code, message: message}
}

func (e *Error) Error() string { return e.message }

func (e *Error) Code() string { return e.code }

type coded interface {
	error
	Code() string
}

func Ok(message string, data any) Envelope {
	return Envelope{Success: true, Message: message, Data: data}
}

func Fail(err error) Envelope {
	return FailWith(err, nil)
}

func Describe(err error) (code, message string) {
	var c coded
	if errors.As(err, &c) {
		return c.Code(), c.Error()
	}
	return CodeInternal, "Something went wrong. Please try again."
}

func FailWith(err error, extra map[string]any) Envelope {
	code, message := Describe(err)
	data := map[string]any{"code": code}
	for k, v := range extra {
		data[k] = v
	}
	return Envelope{Success: false, Message: message, Data: data}
}
