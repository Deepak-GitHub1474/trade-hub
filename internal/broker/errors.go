package broker

import "errors"

const (
	CodeSessionExpired = "SESSION_EXPIRED"
	CodeCredentials    = "INVALID_CREDENTIALS"
	CodeRejected       = "BROKER_REJECTED"
	CodeUnavailable    = "BROKER_UNAVAILABLE"
	CodeRateLimited    = "BROKER_RATE_LIMITED"
	CodeInvalid        = "INVALID_REQUEST"
	CodeNotFound       = "INSTRUMENT_NOT_FOUND"
)

type Error struct {
	code    string
	message string
}

func (e *Error) Error() string { return e.message }

func (e *Error) Code() string { return e.code }

func SessionExpired(message string) error { return &Error{CodeSessionExpired, message} }

func BadCredentials(message string) error { return &Error{CodeCredentials, message} }

func Refused(message string) error { return &Error{CodeRejected, message} }

func Unavailable(message string) error { return &Error{CodeUnavailable, message} }

func RateLimited(message string) error { return &Error{CodeRateLimited, message} }

func Invalid(message string) error { return &Error{CodeInvalid, message} }

func NotFound(message string) error { return &Error{CodeNotFound, message} }

func Is(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.code == code
}
