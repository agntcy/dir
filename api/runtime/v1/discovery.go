// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package v1

// DegradedProvidersTrailer is the gRPC trailer in which a server federating over
// discovery providers names the providers that failed to answer, one metadata
// value per provider, as "<name>: <reason>".
//
// A provider that is down must not fail the call: the workloads the others
// returned are still true, and a listing that errors because one cluster is
// unreachable is less useful than one that says so. But ListWorkloads returns a
// bare stream of workloads with no envelope to carry the fact in, and a short
// list is indistinguishable from a quiet provider. A trailer is the one channel
// that reports it without changing what the stream carries, and a client that
// ignores trailers still gets every workload that could be collected.
const DegradedProvidersTrailer = "dir-degraded-providers"
