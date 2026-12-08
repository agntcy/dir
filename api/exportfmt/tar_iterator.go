// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package exportfmt

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"iter"
	"slices"
)

// MaxTarBytes bounds how many bytes an archive may decompress to. Skill
// bundles are publisher data, and without a bound a small gzip stream can
// expand until memory or disk runs out.
const MaxTarBytes = 64 << 20

// ErrTarTooLarge is returned when an archive decompresses past its bound.
var ErrTarTooLarge = errors.New("archive exceeds maximum decompressed size")

type TarIteratorOptions struct {
	typeflags []byte
	maxBytes  int64
}

type TarIteratorOption func(*TarIteratorOptions)

func WithTypeflag(typeflag byte) TarIteratorOption {
	return func(opts *TarIteratorOptions) {
		opts.typeflags = append(opts.typeflags, typeflag)
	}
}

// WithMaxBytes overrides MaxTarBytes.
func WithMaxBytes(maxBytes int64) TarIteratorOption {
	return func(opts *TarIteratorOptions) {
		opts.maxBytes = maxBytes
	}
}

type TarIterator iter.Seq2[*TarEntry, error]

type TarEntry struct {
	header  *tar.Header
	payload []byte
}

func NewTarIterator(raw []byte, opts ...TarIteratorOption) (TarIterator, error) {
	o := TarIteratorOptions{maxBytes: MaxTarBytes}
	for _, opt := range opts {
		opt(&o)
	}

	gzipReader, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid gzip: %w", err)
	}

	tarReader := tar.NewReader(&cappedReader{r: gzipReader, remaining: o.maxBytes})

	return func(yield func(*TarEntry, error) bool) {
		defer gzipReader.Close()

		for {
			header, err := tarReader.Next()
			if errors.Is(err, io.EOF) {
				return
			}

			if err != nil {
				yield(nil, err)

				return
			}

			entry, err := readTarEntry(tarReader, header)
			if err != nil {
				yield(nil, err)

				return
			}

			if o.typeflags != nil && !slices.Contains(o.typeflags, header.Typeflag) {
				continue
			}

			if !yield(entry, nil) {
				return
			}
		}
	}, nil
}

func readTarEntry(tarReader *tar.Reader, header *tar.Header) (*TarEntry, error) {
	reader := io.Reader(tarReader)
	if header.Size >= 0 {
		reader = io.LimitReader(tarReader, header.Size)
	}

	payload, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("read tar entry: %w", err)
	}

	return &TarEntry{
		header:  header,
		payload: payload,
	}, nil
}

// cappedReader fails once more than remaining bytes have been read from r.
type cappedReader struct {
	r         io.Reader
	remaining int64
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if int64(len(p)) > c.remaining+1 {
		p = p[:c.remaining+1]
	}

	n, err := c.r.Read(p)
	c.remaining -= int64(n)

	if c.remaining < 0 {
		return n, ErrTarTooLarge
	}

	return n, err //nolint:wrapcheck // io.Reader contract: io.EOF must reach the caller unwrapped
}
