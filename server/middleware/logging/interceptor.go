// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

// Package logging provides gRPC interceptors for structured request/response logging.
package logging

import (
	"context"
	"log/slog"

	grpc_logging "github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/logging"
)

// rawErrorKey is the field go-grpc-middleware writes a failed call's error to,
// as the status error's full text: "rpc error: code = X desc = Y". The
// middleware has no option to leave it out.
const rawErrorKey = "grpc.error"

// pairSize is the length of one key-value pair in the middleware's fields.
const pairSize = 2

// InterceptorLogger adapts slog.Logger to the grpc-middleware Logger interface.
// This allows go-grpc-middleware to use our existing slog-based logging infrastructure.
// When the fields carry MessageKey (see ErrorFields), it drops rawErrorKey, which
// would repeat the code and the message in one string.
func InterceptorLogger(l *slog.Logger) grpc_logging.Logger {
	return grpc_logging.LoggerFunc(func(ctx context.Context, lvl grpc_logging.Level, msg string, fields ...any) {
		l.Log(ctx, slog.Level(lvl), msg, withoutRawError(fields)...)
	})
}

// withoutRawError returns fields without rawErrorKey when they hold MessageKey,
// and fields unchanged otherwise.
func withoutRawError(fields []any) []any {
	if !hasKey(fields, MessageKey) {
		return fields
	}

	kept := make([]any, 0, len(fields))

	for i := 0; i < len(fields); i += pairSize {
		if fields[i] == rawErrorKey && i+1 < len(fields) {
			continue
		}

		kept = append(kept, fields[i:min(i+pairSize, len(fields))]...)
	}

	return kept
}

// hasKey reports whether the key-value pairs in fields hold key.
func hasKey(fields []any, key string) bool {
	for i := 0; i < len(fields); i += pairSize {
		if fields[i] == key {
			return true
		}
	}

	return false
}
