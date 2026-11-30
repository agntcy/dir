// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

// Package grpcerr adds context to gRPC status errors and logs them without
// repeating their text.
//
// A status error prints as "rpc error: code = X desc = Y". Formatting one into
// another error with %v or %w, or logging it as a plain value, repeats that
// prefix at every layer and leaves the code inside the text. The rules:
//
//   - Create a status where its code is decided. Above that, add context with
//     Wrap, which keeps the code, the details and the wrapped error, and never
//     nests the prefix. Do not
//     write status.Errorf(codes.X, "...: %v", err) or fmt.Errorf("...: %w", err)
//     for an err that may carry a status: the first nests the prefix and
//     replaces the code, the second puts the prefix in the middle of the text.
//   - Do not replace a code you received unless the mapping is deliberate.
//   - Log errors with Attr, which writes the message and the gRPC code as
//     separate fields. Log an error or return it, not both.
//   - Keep status messages on one line; put structured detail in status
//     details.
package grpcerr

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	// ErrorKey is the log field that holds an error's message.
	ErrorKey = "error"

	// CodeKey is the log field that holds the gRPC code of a logged error. It
	// is the field the gRPC logging interceptor writes the call's code to.
	CodeKey = "grpc.code"

	// statusPrefix and descSeparator frame the text of a status error:
	// "rpc error: code = NotFound desc = record not found".
	statusPrefix  = "rpc error: code = "
	descSeparator = " desc = "
)

// grpcStatus is an error that carries a gRPC status.
type grpcStatus interface {
	error
	GRPCStatus() *status.Status
}

// split returns the status err carries, directly or wrapped, and err's text
// without that status's prefix. A context error carries the status grpc-go
// gives it: Canceled or DeadlineExceeded. The status is nil when err carries
// none.
func split(err error) (*status.Status, string) {
	if carrier, ok := errors.AsType[grpcStatus](err); ok {
		if st := carrier.GRPCStatus(); st != nil && st.Code() != codes.OK {
			// err may wrap the status error: keep the context the wrapping
			// added, and drop only the status error's prefix.
			return st, strings.Replace(err.Error(), carrier.Error(), st.Message(), 1)
		}
	}

	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err), err.Error()
	}

	return nil, err.Error()
}

// statusError is the error Wrap returns: a status error that keeps the error
// it was made from, so errors.Is and errors.As still find what that error
// wraps, such as a sentinel or a context error.
type statusError struct {
	st    *status.Status
	cause error
}

// Error prints the status the way grpc-go prints its own status errors.
func (e *statusError) Error() string {
	return e.st.Err().Error()
}

// GRPCStatus is where status.FromError, and so grpc-go, reads the code,
// message and details from.
func (e *statusError) GRPCStatus() *status.Status {
	return e.st
}

// Unwrap returns the error Wrap was given.
func (e *statusError) Unwrap() error {
	return e.cause
}

// Wrap returns a status error whose message is msg, a colon, and err's
// message without its status prefix. When err carries a status, directly or
// wrapped, the result keeps its code and details. A context error becomes
// Canceled or DeadlineExceeded, and any other error gets the fallback code; a
// fallback of codes.OK becomes codes.Unknown, since an error must not read as
// a success. An empty msg adds no context. The result unwraps to err, so
// errors.Is and errors.As see through it as they see through
// fmt.Errorf("...: %w", err). Wrap returns nil when err is nil.
func Wrap(err error, fallback codes.Code, msg string) error {
	if err == nil {
		return nil
	}

	st, text := split(err)
	if msg != "" {
		text = msg + ": " + text
	}

	if st == nil {
		if fallback == codes.OK {
			fallback = codes.Unknown
		}

		return &statusError{st: status.New(fallback, text), cause: err}
	}

	proto := st.Proto()
	proto.Message = text

	return &statusError{st: status.FromProto(proto), cause: err}
}

// Message returns err's text without the "rpc error: code = X desc = " prefix
// of the status it carries, keeping any context that wrapping added. It is the
// text to show where the code is shown apart, or not at all. Message returns
// "" when err is nil.
func Message(err error) string {
	if err == nil {
		return ""
	}

	_, text := split(err)

	return text
}

// Attr returns err as log fields: ErrorKey holds Message(err) and, when err
// carries a status, CodeKey holds its code. Pass it in place of "error", err,
// with the call's other fields as attributes too:
//
//	logger.Warn("Failed to pull record", slog.String("cid", cid), grpcerr.Attr(err))
//
// Attr returns an empty attribute, which handlers skip, when err is nil.
func Attr(err error) slog.Attr {
	if err == nil {
		return slog.Attr{}
	}

	st, text := split(err)
	if st == nil {
		return slog.String(ErrorKey, text)
	}

	// A group without a key is inlined: both fields sit beside the others.
	return slog.Group("", slog.String(ErrorKey, text), slog.String(CodeKey, st.Code().String()))
}

// Parse reads text in the form a status error prints, "rpc error: code = X
// desc = Y", back into a status. It is for status errors that crossed a
// transport as plain text, such as libp2p RPC. ok is false when text is not
// in that form, or names codes.OK: no error carries an OK status, and a status
// read from a peer's text must not turn its error into a success.
func Parse(text string) (*status.Status, bool) {
	rest, found := strings.CutPrefix(text, statusPrefix)
	if !found {
		return nil, false
	}

	name, desc, found := strings.Cut(rest, descSeparator)
	if !found {
		return nil, false
	}

	code, found := codeNamed(name)
	if !found || code == codes.OK {
		return nil, false
	}

	return status.New(code, desc), true
}

// codeNamed returns the code whose String() is name. codes.Code reads only the
// canonical upper-case names, while status errors print the Go names.
func codeNamed(name string) (codes.Code, bool) {
	for code := range codes.Unauthenticated + 1 {
		if code.String() == name {
			return code, true
		}
	}

	return codes.Unknown, false
}
