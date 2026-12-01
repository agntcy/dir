// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package grpcerr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestWrap(t *testing.T) {
	notFound := status.Error(codes.NotFound, "record not found: cid1")

	tests := []struct {
		name     string
		err      error
		fallback codes.Code
		msg      string
		wantCode codes.Code
		wantMsg  string
	}{
		{
			name:     "status error keeps its code",
			err:      notFound,
			fallback: codes.Internal,
			msg:      "failed to pull record",
			wantCode: codes.NotFound,
			wantMsg:  "failed to pull record: record not found: cid1",
		},
		{
			name:     "status error wrapped by fmt keeps the wrapping context",
			err:      fmt.Errorf("lookup cid1: %w", notFound),
			fallback: codes.Internal,
			msg:      "failed to push referrer",
			wantCode: codes.NotFound,
			wantMsg:  "failed to push referrer: lookup cid1: record not found: cid1",
		},
		{
			name:     "wrapping twice does not nest",
			err:      Wrap(notFound, codes.Internal, "inner"),
			fallback: codes.Internal,
			msg:      "outer",
			wantCode: codes.NotFound,
			wantMsg:  "outer: inner: record not found: cid1",
		},
		{
			name:     "stream error from a canceled client stays Canceled",
			err:      status.Error(codes.Canceled, "context canceled"),
			fallback: codes.Internal,
			msg:      "failed to receive record reference",
			wantCode: codes.Canceled,
			wantMsg:  "failed to receive record reference: context canceled",
		},
		{
			name:     "context cancellation becomes Canceled",
			err:      fmt.Errorf("client disconnected: %w", context.Canceled),
			fallback: codes.Internal,
			msg:      "search",
			wantCode: codes.Canceled,
			wantMsg:  "search: client disconnected: context canceled",
		},
		{
			name:     "context deadline becomes DeadlineExceeded",
			err:      context.DeadlineExceeded,
			fallback: codes.Internal,
			msg:      "search",
			wantCode: codes.DeadlineExceeded,
			wantMsg:  "search: context deadline exceeded",
		},
		{
			name:     "plain error gets the fallback code",
			err:      errors.New("disk full"),
			fallback: codes.Internal,
			msg:      "failed to push record",
			wantCode: codes.Internal,
			wantMsg:  "failed to push record: disk full",
		},
		{
			name:     "an OK fallback becomes Unknown, so the error is not lost",
			err:      errors.New("disk full"),
			fallback: codes.OK,
			msg:      "failed to push record",
			wantCode: codes.Unknown,
			wantMsg:  "failed to push record: disk full",
		},
		{
			name:     "empty msg adds no context",
			err:      notFound,
			fallback: codes.Internal,
			wantCode: codes.NotFound,
			wantMsg:  "record not found: cid1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Wrap(tt.err, tt.fallback, tt.msg)
			require.Error(t, got)

			st, ok := status.FromError(got)
			require.True(t, ok, "Wrap must return a status error")
			require.Equal(t, tt.wantCode, st.Code())
			require.Equal(t, tt.wantMsg, st.Message())
			require.Equal(t, 1, strings.Count(got.Error(), statusPrefix), "the prefix must appear once: %s", got)
		})
	}
}

func TestWrapNil(t *testing.T) {
	require.NoError(t, Wrap(nil, codes.Internal, "unused"))
}

// Wrap stands in for fmt.Errorf("...: %w", err), so it must keep what err
// wraps visible to errors.Is and errors.As.
func TestWrapKeepsTheCause(t *testing.T) {
	sentinel := errors.New("list cap reached")
	notFound := status.Error(codes.NotFound, "record not found: cid1")

	require.ErrorIs(t, Wrap(fmt.Errorf("walk: %w", sentinel), codes.Internal, "list referrers"), sentinel)
	require.ErrorIs(t, Wrap(context.Canceled, codes.Internal, "search"), context.Canceled)
	require.ErrorIs(t, Wrap(Wrap(notFound, codes.Internal, "inner"), codes.Internal, "outer"), notFound)

	// A Wrap result wrapped again by fmt still gives up its code.
	require.Equal(t, codes.NotFound, status.Code(fmt.Errorf("pull: %w", Wrap(notFound, codes.Internal, "lookup"))))
}

func TestWrapKeepsDetails(t *testing.T) {
	st, err := status.New(codes.InvalidArgument, "bad request").
		WithDetails(&errdetails.BadRequest{FieldViolations: []*errdetails.BadRequest_FieldViolation{
			{Field: "record_ref", Description: "value is required"},
		}})
	require.NoError(t, err)

	got := status.Convert(Wrap(st.Err(), codes.Internal, "push referrer"))

	require.Equal(t, codes.InvalidArgument, got.Code())
	require.Equal(t, "push referrer: bad request", got.Message())
	require.Len(t, got.Details(), 1)
}

func TestMessage(t *testing.T) {
	require.Empty(t, Message(nil))
	require.Equal(t, "disk full", Message(errors.New("disk full")))
	require.Equal(t, "record not found: cid1", Message(status.Error(codes.NotFound, "record not found: cid1")))
	require.Equal(t,
		"open the event stream: connection refused",
		Message(fmt.Errorf("open the event stream: %w", status.Error(codes.Unavailable, "connection refused"))),
	)
}

func TestAttr(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "status error logs its message and code apart",
			err:  fmt.Errorf("the event stream failed: %w", status.Error(codes.Unavailable, "connection refused")),
			want: `level=WARN msg=failed cid=cid1 error="the event stream failed: connection refused" grpc.code=Unavailable`,
		},
		{
			name: "plain error logs its message only",
			err:  errors.New("disk full"),
			want: `level=WARN msg=failed cid=cid1 error="disk full"`,
		},
		{
			name: "nil error logs nothing",
			err:  nil,
			want: `level=WARN msg=failed cid=cid1`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer

			logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{
				ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
					if a.Key == slog.TimeKey {
						return slog.Attr{}
					}

					return a
				},
			}))

			logger.Warn("failed", slog.String("cid", "cid1"), Attr(tt.err))

			require.Equal(t, tt.want+"\n", buf.String())
		})
	}
}

func TestParse(t *testing.T) {
	remote := status.Error(codes.NotFound, "failed to lookup: record not found: cid1")

	st, ok := Parse(remote.Error())
	require.True(t, ok)
	require.Equal(t, codes.NotFound, st.Code())
	require.Equal(t, "failed to lookup: record not found: cid1", st.Message())

	for _, text := range []string{
		"failed to open stream: i/o deadline reached",
		"rpc error: code = NotFound",
		"rpc error: code = NoSuchCode desc = x",
		"rpc error: code = OK desc = x", // no error carries OK; a peer's text must not turn into a success
		"",
	} {
		_, ok := Parse(text)
		require.False(t, ok, "%q is not a status error text", text)
	}
}

func TestParseEveryCode(t *testing.T) {
	for code := range codes.Unauthenticated + 1 {
		if code == codes.OK {
			continue // an OK status is not an error and has no text
		}

		st, ok := Parse(status.Error(code, "x").Error())
		require.True(t, ok, code.String())
		require.Equal(t, code, st.Code())
	}
}
