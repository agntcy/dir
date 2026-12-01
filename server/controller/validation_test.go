// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// An error from protovalidate that lists no violations, such as a rule that
// does not compile, is still the request's InvalidArgument, with its text on
// one line after the context.
func TestInvalidRequestWithoutViolations(t *testing.T) {
	st := status.Convert(invalidRequest(errors.New("compilation error: bad rule")))

	require.Equal(t, codes.InvalidArgument, st.Code())
	require.Equal(t, "invalid request: compilation error: bad rule", st.Message())
	require.Empty(t, st.Details())
}
