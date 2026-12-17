// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"context"
	"errors"
	"fmt"
	"io"

	runtimev1 "github.com/agntcy/dir/api/runtime/v1"
	"github.com/agntcy/dir/client/streaming"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func (c *Client) GetWorkload(ctx context.Context, workloadID string) (*runtimev1.Workload, error) {
	workload, err := c.DiscoveryServiceClient.GetWorkload(ctx, &runtimev1.GetWorkloadRequest{
		Id: workloadID,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get workload %s: %w", workloadID, err)
	}

	return workload, nil
}

func (c *Client) ListWorkloadsStream(ctx context.Context, labels map[string]string) (streaming.StreamResult[runtimev1.Workload], error) {
	return c.ListWorkloadsStreamWithRequest(ctx, &runtimev1.ListWorkloadsRequest{
		Labels: labels,
	})
}

// ListWorkloadsStreamWithRequest streams the workloads matching every filter set in req.
func (c *Client) ListWorkloadsStreamWithRequest(ctx context.Context, req *runtimev1.ListWorkloadsRequest) (streaming.StreamResult[runtimev1.Workload], error) {
	stream, err := c.DiscoveryServiceClient.ListWorkloads(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to create list workload stream: %w", err)
	}

	//nolint:wrapcheck
	return streaming.ProcessServerStream(ctx, stream)
}

func (c *Client) ListWorkloads(ctx context.Context, labels map[string]string) ([]*runtimev1.Workload, error) {
	return c.ListWorkloadsWithRequest(ctx, &runtimev1.ListWorkloadsRequest{
		Labels: labels,
	})
}

// ListWorkloadsWithRequestReport returns the workloads matching every filter set
// in req, together with the providers that failed to answer.
//
// A server federating over providers reports a provider it could not reach in a
// trailer rather than by failing, so a caller that wants the listing and the
// truth about how complete it is needs both halves. Degraded providers are
// reported in the server's own words, as "<name>: <reason>", and an empty slice
// means every provider asked answered.
func (c *Client) ListWorkloadsWithRequestReport(
	ctx context.Context,
	req *runtimev1.ListWorkloadsRequest,
) ([]*runtimev1.Workload, []string, error) {
	var trailer metadata.MD

	stream, err := c.DiscoveryServiceClient.ListWorkloads(ctx, req, grpc.Trailer(&trailer))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create list workload stream: %w", err)
	}

	var workloads []*runtimev1.Workload

	for {
		workload, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			// The trailer is read even on failure: it is what distinguishes one bad
			// provider from a server that could not answer at all.
			return workloads, trailer.Get(runtimev1.DegradedProvidersTrailer), fmt.Errorf("failed to list workloads: %w", err)
		}

		workloads = append(workloads, workload)
	}

	return workloads, trailer.Get(runtimev1.DegradedProvidersTrailer), nil
}

// ListWorkloadsWithRequest returns the workloads matching every filter set in req.
func (c *Client) ListWorkloadsWithRequest(ctx context.Context, req *runtimev1.ListWorkloadsRequest) ([]*runtimev1.Workload, error) {
	// Use channel to communicate error safely (no race condition)
	result, err := c.ListWorkloadsStreamWithRequest(ctx, req)
	if err != nil {
		return nil, err
	}

	// Check for results
	var errs error

	var workloads []*runtimev1.Workload

	for {
		select {
		case err := <-result.ErrCh():
			errs = errors.Join(errs, err)
		case resp := <-result.ResCh():
			workloads = append(workloads, resp)
		case <-result.DoneCh():
			return workloads, errs
		}
	}
}
