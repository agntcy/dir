// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"strings"
	"testing"

	"github.com/agntcy/dir/utils/grpcerr"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"
)

const bufconnSize = 1 << 20

// finishedCall serves one call through ServerOptions, with handler answering
// it, and returns the fields of the interceptor's "finished call" log line.
func finishedCall(t *testing.T, handler grpc.StreamHandler) map[string]any {
	t.Helper()

	var buf bytes.Buffer

	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	lis := bufconn.Listen(bufconnSize)
	srv := grpc.NewServer(append(ServerOptions(logger, false), grpc.UnknownServiceHandler(handler))...)

	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)

	err = conn.Invoke(t.Context(), "/test.Service/Fail", &emptypb.Empty{}, &emptypb.Empty{})
	require.Error(t, err)

	require.NoError(t, conn.Close())
	srv.GracefulStop()

	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		var fields map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &fields))

		if fields["msg"] == "finished call" {
			return fields
		}
	}

	t.Fatalf("no finished call line in:\n%s", buf.String())

	return nil
}

func TestFinishedCallLogsCodeAndMessageApart(t *testing.T) {
	fields := finishedCall(t, func(any, grpc.ServerStream) error {
		inner := status.Error(codes.NotFound, "record not found: cid1")

		return grpcerr.Wrap(inner, codes.Internal, "failed to pull record")
	})

	require.Equal(t, "NotFound", fields["grpc.code"])
	require.Equal(t, "failed to pull record: record not found: cid1", fields[MessageKey])
	require.NotContains(t, fields, rawErrorKey)
	require.Equal(t, "INFO", fields["level"])
}

func TestFinishedCallKeepsLevelOfServerErrors(t *testing.T) {
	fields := finishedCall(t, func(any, grpc.ServerStream) error {
		return status.Error(codes.Internal, "database unavailable")
	})

	require.Equal(t, "Internal", fields["grpc.code"])
	require.Equal(t, "database unavailable", fields[MessageKey])
	require.NotContains(t, fields, rawErrorKey)
	require.Equal(t, "ERROR", fields["level"])
}

func TestWithoutRawError(t *testing.T) {
	tests := []struct {
		name   string
		fields []any
		want   []any
	}{
		{
			name:   "drops the raw error beside the message",
			fields: []any{"grpc.code", "NotFound", rawErrorKey, "rpc error: code = NotFound desc = x", MessageKey, "x"},
			want:   []any{"grpc.code", "NotFound", MessageKey, "x"},
		},
		{
			name:   "keeps the raw error when there is no message",
			fields: []any{"grpc.code", "NotFound", rawErrorKey, "rpc error: code = NotFound desc = x"},
			want:   []any{"grpc.code", "NotFound", rawErrorKey, "rpc error: code = NotFound desc = x"},
		},
		{
			name:   "keeps a trailing key without a value",
			fields: []any{MessageKey, "x", "dangling"},
			want:   []any{MessageKey, "x", "dangling"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, withoutRawError(tt.fields))
		})
	}
}
