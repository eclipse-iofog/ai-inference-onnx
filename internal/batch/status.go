package batch

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"google.golang.org/grpc/codes"
)

// Kind is the class of a refused or failed infer call.
type Kind int

const (
	// KindRuntime is a run the model could not finish.
	KindRuntime Kind = iota
	// KindLoading is a model that is being loaded.
	KindLoading
	// KindNotFound is an unknown model name, or a version the policy did not select.
	KindNotFound
	// KindUnavailable is a model that is known and cannot run. The reason is the stored load reason.
	KindUnavailable
	// KindQueueFull is a version whose queue already holds its waiting limit.
	KindQueueFull
	// KindQueueTimeout is a request whose timeout parameter elapsed while it waited in the queue.
	KindQueueTimeout
	// KindUnimplemented is an operation this engine does not perform.
	KindUnimplemented
	// KindBusy is a request that does not fit in the bytes all callers may hold.
	KindBusy
	// KindSlowBody is a request whose body did not arrive in time.
	KindSlowBody
)

const (
	queueFullText    = "request queue for this model is full"
	queueTimeoutText = "request timeout elapsed while waiting in the queue"
	deadlineText     = "call deadline elapsed"
	canceledText     = "call was canceled"
	runtimeText      = "model run failed"
	busyText         = "server is busy with other requests"
	slowBodyText     = "request body did not arrive in time"
)

// busyRetry is the Retry-After value, in seconds, of a request that did not fit.
const busyRetry = 1

// Error is a refused or failed infer call. Its text never contains tensor values.
type Error struct {
	// Kind selects the status row.
	Kind Kind
	// Reason is the text returned to the caller.
	Reason string
}

// Error returns the reason.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Reason
}

// ErrQueueFull is returned when a version's queue already holds its waiting limit. The request was not queued.
var ErrQueueFull error = &Error{Kind: KindQueueFull, Reason: queueFullText}

// ErrQueueTimeout is returned when a request's timeout parameter elapsed while it waited in the queue.
var ErrQueueTimeout error = &Error{Kind: KindQueueTimeout, Reason: queueTimeoutText}

// ErrBusy is returned when the request does not fit in the bytes all callers may hold.
var ErrBusy error = &Error{Kind: KindBusy, Reason: busyText}

// ErrSlowBody is returned when a request body did not arrive in time.
var ErrSlowBody error = &Error{Kind: KindSlowBody, Reason: slowBodyText}

// Loading returns the result for a model that is being loaded. reason is the text the repository recorded.
func Loading(reason string) error {
	return &Error{Kind: KindLoading, Reason: reason}
}

// NotFound returns the result for an unknown model name or a version the policy did not select.
func NotFound(reason string) error {
	return &Error{Kind: KindNotFound, Reason: reason}
}

// Unavailable returns the result for a model that cannot run. reason is the stored load reason.
func Unavailable(reason string) error {
	return &Error{Kind: KindUnavailable, Reason: reason}
}

// Unimplemented returns the result for an operation this engine does not perform.
func Unimplemented(reason string) error {
	return &Error{Kind: KindUnimplemented, Reason: reason}
}

// GateError converts a call-gate answer into a result.
// status is 503 while the model is loading and 404 for an unknown name or version.
// Any other status with a non-empty reason is an unavailable model. Otherwise the call may proceed and the result is nil.
func GateError(status int, reason string) error {
	switch {
	case status == http.StatusServiceUnavailable:
		return Loading(reason)
	case status == http.StatusNotFound:
		return NotFound(reason)
	case reason != "":
		return Unavailable(reason)
	default:
		return nil
	}
}

const (
	errorKindInvalid       = "invalid"
	errorKindLoading       = "loading"
	errorKindNotFound      = "not_found"
	errorKindUnavailable   = "unavailable"
	errorKindQueueFull     = "queue_full"
	errorKindQueueTimeout  = "queue_timeout"
	errorKindDeadline      = "deadline"
	errorKindCanceled      = "canceled"
	errorKindUnimplemented = "unimplemented"
	errorKindRuntime       = "runtime"
	errorKindMethod        = "method_not_allowed"
	errorKindBusy          = "busy"
	errorKindSlowBody      = "slow_body"
)

// Result is how one transport writes an infer outcome.
type Result struct {
	// HTTP is the response status code.
	HTTP int
	// GRPC is the status code.
	GRPC codes.Code
	// Message is the error text. It is empty on success.
	Message string
	// Level is the log level of the outcome: debug for success, warn for a rejected caller, error for a failed run.
	Level slog.Level
	// ErrorKind classifies a failed outcome for the log. It is empty on success.
	ErrorKind string
	// RetryAfter is the number of seconds after which the caller may try again. Zero means the result gives no time.
	RetryAfter int
}

// Status maps an infer outcome to its HTTP and gRPC result. A nil error is success.
// A context deadline and a canceled context are their own rows. An error this package did not classify is a runtime failure.
func Status(err error) Result {
	if err == nil {
		return Result{HTTP: http.StatusOK, GRPC: codes.OK, Level: slog.LevelDebug}
	}
	var invalid *InvalidError
	if errors.As(err, &invalid) {
		return rejected(http.StatusBadRequest, codes.InvalidArgument, invalid.Error(), errorKindInvalid)
	}
	var e *Error
	if errors.As(err, &e) {
		switch e.Kind {
		case KindLoading:
			return rejected(http.StatusServiceUnavailable, codes.Unavailable, e.Reason, errorKindLoading)
		case KindQueueFull:
			return rejected(http.StatusServiceUnavailable, codes.Unavailable, e.Reason, errorKindQueueFull)
		case KindBusy:
			result := rejected(http.StatusServiceUnavailable, codes.Unavailable, e.Reason, errorKindBusy)
			result.RetryAfter = busyRetry
			return result
		case KindSlowBody:
			return rejected(http.StatusRequestTimeout, codes.DeadlineExceeded, e.Reason, errorKindSlowBody)
		case KindNotFound:
			return rejected(http.StatusNotFound, codes.NotFound, e.Reason, errorKindNotFound)
		case KindUnavailable:
			return rejected(http.StatusServiceUnavailable, codes.Unavailable, e.Reason, errorKindUnavailable)
		case KindQueueTimeout:
			return rejected(http.StatusGatewayTimeout, codes.DeadlineExceeded, e.Reason, errorKindQueueTimeout)
		case KindUnimplemented:
			return rejected(http.StatusNotImplemented, codes.Unimplemented, e.Reason, errorKindUnimplemented)
		default:
		}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return rejected(http.StatusGatewayTimeout, codes.DeadlineExceeded, deadlineText, errorKindDeadline)
	case errors.Is(err, context.Canceled):
		return rejected(http.StatusBadRequest, codes.Canceled, canceledText, errorKindCanceled)
	default:
	}
	return Result{
		HTTP:      http.StatusInternalServerError,
		GRPC:      codes.Internal,
		Message:   runtimeText + ": " + err.Error(),
		Level:     slog.LevelError,
		ErrorKind: errorKindRuntime,
	}
}

// MethodNotAllowed is the outcome of an infer call that used a method other than POST.
func MethodNotAllowed() Result {
	return rejected(http.StatusMethodNotAllowed, codes.Unimplemented, "method not allowed", errorKindMethod)
}

func rejected(httpStatus int, code codes.Code, message, kind string) Result {
	return Result{HTTP: httpStatus, GRPC: code, Message: message, Level: slog.LevelWarn, ErrorKind: kind}
}
