// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	typesv1alpha1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1alpha1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	storev1 "github.com/agntcy/dir/api/store/v1"
	"github.com/agntcy/dir/server/ingest"
	grpclogging "github.com/agntcy/dir/server/middleware/logging"
	"github.com/agntcy/dir/server/store/oci"
	ociconfig "github.com/agntcy/dir/server/store/oci/config"
	"github.com/agntcy/dir/utils/logging"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/structpb"
)

const statusErrorPrefix = "rpc error:"

const (
	// The interceptor logs a call's end after the client has seen it.
	eventuallyWait = 5 * time.Second
	eventuallyTick = 10 * time.Millisecond

	bufconnSize = 1 << 20
)

// syncBuffer is a bytes.Buffer safe for the server's goroutines to write to
// while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	//nolint:wrapcheck // io.Writer implementations pass through the underlying error unwrapped.
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// storeServer serves a store controller over a local OCI store, with the gRPC
// logging interceptor the apiserver uses. It returns a connection to it and
// the buffer the interceptor (JSON) and the controller's own logger (text)
// write to.
func storeServer(t *testing.T) (*grpc.ClientConn, *syncBuffer) {
	t.Helper()

	logs := &syncBuffer{}

	// The controller's package logger writes through the shared default output.
	logging.SetDefaultOutput(logs)
	t.Cleanup(func() { logging.SetDefaultOutput(os.Stdout) })

	st, err := oci.New(ociconfig.Config{LocalDir: t.TempDir()})
	require.NoError(t, err)

	db := &mockDB{}
	ctrl := NewStoreController(st, db, ingest.New(st, db), nil, nil, servesEverything())

	interceptorLogger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	lis := bufconn.Listen(bufconnSize)
	srv := grpc.NewServer(grpclogging.ServerOptions(interceptorLogger, false)...)
	storev1.RegisterStoreServiceServer(srv, ctrl)

	go func() { _ = srv.Serve(lis) }()

	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)

	t.Cleanup(func() { _ = conn.Close() })

	return conn, logs
}

// finishedCall returns the fields of the interceptor's JSON "finished call"
// log line.
func finishedCall(logs string) (map[string]any, bool) {
	for line := range strings.SplitSeq(strings.TrimSpace(logs), "\n") {
		var fields map[string]any
		if json.Unmarshal([]byte(line), &fields) != nil {
			continue
		}

		if fields["msg"] == "finished call" {
			return fields, true
		}
	}

	return nil, false
}

// missingCID is the CID of a record no test pushes.
func missingCID() string {
	return corev1.New(&typesv1alpha1.Record{Name: "not-pushed", SchemaVersion: "0.7.0"}).GetCid()
}

// A client that cancels a stream is not a server error: every store stream
// is logged with the client's code at INFO, not as an Internal error that
// nests the client's status. The streams come from the service description,
// so a stream added later is covered too.
func TestStoreStreamsCanceledByClientAreNotErrors(t *testing.T) {
	service := storev1.StoreService_ServiceDesc

	for _, desc := range service.Streams {
		t.Run(desc.StreamName, func(t *testing.T) {
			conn, logs := storeServer(t)

			ctx, cancel := context.WithCancel(t.Context())

			stream, err := conn.NewStream(ctx, &desc, "/"+service.ServiceName+"/"+desc.StreamName)
			require.NoError(t, err)

			cancel()

			require.Equal(t, codes.Canceled, status.Code(stream.RecvMsg(&emptypb.Empty{})))

			require.Eventually(t, func() bool {
				_, ok := finishedCall(logs.String())

				return ok
			}, eventuallyWait, eventuallyTick)

			fields, _ := finishedCall(logs.String())
			require.Equal(t, desc.StreamName, fields["grpc.method"])
			require.Equal(t, "Canceled", fields["grpc.code"])
			require.Equal(t, "INFO", fields["level"])
			require.NotContains(t, logs.String(), statusErrorPrefix)
		})
	}
}

// A referrer for a record the node does not hold fails inside a successful
// call: the response's error message reads without nested status text, and
// the server logs the failure with its code.
func TestStorePushReferrerForMissingRecord(t *testing.T) {
	conn, logs := storeServer(t)
	client := storev1.NewStoreServiceClient(conn)
	cid := missingCID()

	stream, err := client.PushReferrer(t.Context())
	require.NoError(t, err)

	data, err := structpb.NewStruct(map[string]any{"k": "v"})
	require.NoError(t, err)

	require.NoError(t, stream.Send(&storev1.PushReferrerRequest{
		RecordRef: &corev1.RecordRef{Cid: cid},
		Type:      corev1.SignatureReferrerType,
		Data:      data,
	}))

	resp, err := stream.Recv()
	require.NoError(t, err)
	require.False(t, resp.GetSuccess())
	require.Equal(t,
		"failed to push referrer for record "+cid+": failed to look up the subject record: record not found: "+cid,
		resp.GetErrorMessage())

	require.NoError(t, stream.CloseSend())

	// The controller's package logger writes the default text format.
	var failure string

	for line := range strings.SplitSeq(logs.String(), "\n") {
		if strings.Contains(line, `msg="Failed to push referrer"`) {
			failure = line
		}
	}

	require.NotEmpty(t, failure, "the failure must be logged: %s", logs.String())
	require.Contains(t, failure, ` error="`+resp.GetErrorMessage()+`"`)
	require.Contains(t, failure, " grpc.code=NotFound")
	require.NotContains(t, logs.String(), statusErrorPrefix)
}

// protovalidate puts each violation on a line of its own; the status lists
// them on one line and carries them as BadRequest details.
func TestStorePushReferrerInvalidRequest(t *testing.T) {
	conn, _ := storeServer(t)
	client := storev1.NewStoreServiceClient(conn)

	stream, err := client.PushReferrer(t.Context())
	require.NoError(t, err)

	require.NoError(t, stream.Send(&storev1.PushReferrerRequest{}))

	_, err = stream.Recv()

	st := status.Convert(err)
	require.Equal(t, codes.InvalidArgument, st.Code())
	require.True(t, strings.HasPrefix(st.Message(), "validation errors: "), st.Message())
	require.NotContains(t, st.Message(), "\n")

	require.Len(t, st.Details(), 1)

	badRequest, ok := st.Details()[0].(*errdetails.BadRequest)
	require.True(t, ok, "details hold %T", st.Details()[0])

	fields := make([]string, 0, len(badRequest.GetFieldViolations()))
	for _, violation := range badRequest.GetFieldViolations() {
		fields = append(fields, violation.GetField())
	}

	require.ElementsMatch(t, []string{"record_ref", "type"}, fields)
}
