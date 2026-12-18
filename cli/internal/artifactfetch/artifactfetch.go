// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

// Package artifactfetch fetches the linked payload of a module artifact for
// export and install.
package artifactfetch

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	typesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/utils/safefetch"
	"github.com/agntcy/oasf-sdk/pkg/descriptor"
	"github.com/spf13/pflag"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	// DefaultMaxSize is the default of --max-artifact-size. A payload is held
	// in memory, and again base64-encoded in the record, so this bounds that.
	DefaultMaxSize int64 = 64 << 20 // 64 MiB

	timeout = 5 * time.Minute
)

// Options are the rules Embed fetches under, set by the command's flags. They
// are the scan's allow_insecure_transport and allow_private_endpoints.
type Options struct {
	// AllowHTTP allows plain http.
	AllowHTTP bool
	// AllowPrivate allows private, loopback and link-local addresses.
	AllowPrivate bool
	// MaxSize bounds a payload, in bytes.
	MaxSize int64
}

// AddFlags registers --allow-http, --allow-private and --max-artifact-size.
func AddFlags(flags *pflag.FlagSet, o *Options) {
	flags.BoolVar(&o.AllowHTTP, "allow-http", false, "Fetch linked artifacts over plain http too")
	flags.BoolVar(&o.AllowPrivate, "allow-private", false,
		"Fetch linked artifacts from private or local addresses too, e.g. a local file server")
	flags.Int64Var(&o.MaxSize, "max-artifact-size", DefaultMaxSize, "Largest linked artifact to fetch, in bytes")
}

// Embed returns the record with the linked payload of the named modules'
// artifacts fetched under o, checked against the artifact's digest
// and size, and filled in as artifact.data. The record itself is left as
// pulled, and is returned as is when those modules link nothing.
func Embed(ctx context.Context, o Options, record *corev1.Record, modules ...string) (*corev1.Record, error) {
	decoded, err := record.Decode()
	if err != nil {
		return record, nil //nolint:nilerr // the format or install reports a record it cannot read
	}

	var embedded *corev1.Record

	for i, module := range decoded.GetModules() {
		a := module.GetArtifact()
		if !slices.Contains(modules, module.GetName()) || a == nil || len(a.Data) > 0 || a.JSON != nil || len(a.URLs) == 0 {
			continue
		}

		payload, err := fetch(ctx, o, a.URLs, &typesv1.Descriptor{Digest: a.Digest, Size: a.Size})
		if err != nil {
			return nil, fmt.Errorf("failed to fetch the %s artifact: %w", module.GetName(), err)
		}

		if embedded == nil {
			embedded = proto.CloneOf(record)
		}

		values := embedded.GetData().GetFields()["modules"].GetListValue().GetValues()
		if i >= len(values) {
			return nil, fmt.Errorf("the record's modules do not match its decoded modules")
		}

		artifact := values[i].GetStructValue().GetFields()["artifact"].GetStructValue()
		if artifact == nil {
			return nil, fmt.Errorf("the %s artifact is not an object", module.GetName())
		}

		artifact.Fields["data"] = structpb.NewStringValue(base64.StdEncoding.EncodeToString(payload))
	}

	if embedded == nil {
		return record, nil
	}

	return embedded, nil
}

// fetch returns the payload from the first of urls whose bytes match want.
func fetch(ctx context.Context, o Options, urls []string, want *typesv1.Descriptor) ([]byte, error) {
	maxSize := o.MaxSize
	if maxSize <= 0 {
		maxSize = DefaultMaxSize
	}

	if want.GetSize() > uint64(maxSize) {
		return nil, fmt.Errorf("artifact is %d bytes, over --max-artifact-size %d", want.GetSize(), maxSize)
	}

	// The digest and size, not the transport, vouch for a payload.
	opts := []safefetch.Option{safefetch.WithMaxBytes(maxSize), safefetch.WithTimeout(timeout)}
	if o.AllowHTTP {
		opts = append(opts, safefetch.WithAllowHTTP())
	}

	if o.AllowPrivate {
		opts = append(opts, safefetch.WithAllowPrivate())
	}

	client := safefetch.New(opts...)
	errs := make([]error, 0, len(urls))

	for _, url := range urls {
		payload, err := client.Get(ctx, url)
		if err == nil {
			err = descriptor.Verify(want, payload)
		}

		if err == nil {
			return payload, nil
		}

		errs = append(errs, fmt.Errorf("%s: %w", url, err))
	}

	err := errors.Join(errs...)

	isHTTP := func(url string) bool { return strings.HasPrefix(url, "http://") }
	if !o.AllowHTTP && slices.ContainsFunc(urls, isHTTP) {
		err = fmt.Errorf("%w\nhint: pass --allow-http to fetch over plain http", err)
	}

	if !o.AllowPrivate && errors.Is(err, safefetch.ErrDisallowedAddress) {
		err = fmt.Errorf("%w\nhint: pass --allow-private to fetch from a private or local address", err)
	}

	return nil, err
}
