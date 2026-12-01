// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package rpc

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRemoteError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode codes.Code
		wantMsg  string
	}{
		{
			// libp2p RPC hands back only the text of the status the peer answered with.
			name:     "the peer's code survives the transport",
			err:      errors.New(status.Error(codes.NotFound, "failed to lookup: record not found: cid1").Error()),
			wantCode: codes.NotFound,
			wantMsg:  "failed to call remote peer: failed to lookup: record not found: cid1",
		},
		{
			name:     "a transport failure is Internal",
			err:      errors.New("failed to open stream: i/o deadline reached"),
			wantCode: codes.Internal,
			wantMsg:  "failed to call remote peer: failed to open stream: i/o deadline reached",
		},
		{
			// A peer's text that claims OK must not turn its error into a success.
			name:     "a peer error that claims OK is Internal",
			err:      errors.New("rpc error: code = OK desc = all good"),
			wantCode: codes.Internal,
			wantMsg:  "failed to call remote peer: rpc error: code = OK desc = all good",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := remoteError(tt.err)
			require.Error(t, err)

			st := status.Convert(err)

			require.Equal(t, tt.wantCode, st.Code())
			require.Equal(t, tt.wantMsg, st.Message())
		})
	}
}
