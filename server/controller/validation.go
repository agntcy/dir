// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"errors"
	"strings"

	"buf.build/go/protovalidate"
	"github.com/agntcy/dir/utils/grpcerr"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// invalidRequest returns the InvalidArgument status for a request that failed
// protovalidate. Its message lists the violations on one line, where
// protovalidate puts each on a line of its own, and its details hold them as
// BadRequest field violations, for clients to read without parsing the text.
func invalidRequest(err error) error {
	var validationErr *protovalidate.ValidationError

	if !errors.As(err, &validationErr) || len(validationErr.Violations) == 0 {
		return grpcerr.Wrap(err, codes.InvalidArgument, "invalid request")
	}

	texts := make([]string, 0, len(validationErr.Violations))
	fieldViolations := make([]*errdetails.BadRequest_FieldViolation, 0, len(validationErr.Violations))

	for _, violation := range validationErr.Violations {
		texts = append(texts, violation.String())
		fieldViolations = append(fieldViolations, &errdetails.BadRequest_FieldViolation{
			Field:       protovalidate.FieldPathString(violation.Proto.GetField()),
			Description: violation.Proto.GetMessage(),
		})
	}

	// The same wording protovalidate uses, on one line.
	prefix := "validation error: "
	if len(texts) > 1 {
		prefix = "validation errors: "
	}

	st := status.New(codes.InvalidArgument, prefix+strings.Join(texts, "; "))

	withDetails, detailsErr := st.WithDetails(&errdetails.BadRequest{FieldViolations: fieldViolations})
	if detailsErr != nil {
		return st.Err() //nolint:wrapcheck // the status is the error the client gets
	}

	return withDetails.Err() //nolint:wrapcheck // the status is the error the client gets
}
