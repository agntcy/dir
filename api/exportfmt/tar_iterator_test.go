// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package exportfmt_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"

	"github.com/agntcy/dir/api/exportfmt"
	"github.com/stretchr/testify/require"
)

// gzipTar returns a gzip tar holding one regular file of size zero bytes.
// Zeros compress to almost nothing, so the archive is far smaller than what it
// expands to.
func gzipTar(t *testing.T, name string, size int) []byte {
	t.Helper()

	var buf bytes.Buffer

	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(size), Typeflag: tar.TypeReg}))
	_, err := tw.Write(make([]byte, size))
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gzw.Close())

	return buf.Bytes()
}

func readAll(iterator exportfmt.TarIterator) error {
	for _, err := range iterator {
		if err != nil {
			return err
		}
	}

	return nil
}

func TestTarIterator_MaxBytes(t *testing.T) {
	t.Parallel()

	archive := gzipTar(t, "SKILL.md", 64<<10)
	require.Less(t, len(archive), 1<<10, "test invalid: the archive must be far smaller than what it expands to")

	iterator, err := exportfmt.NewTarIterator(archive, exportfmt.WithMaxBytes(32<<10))
	require.NoError(t, err)
	require.ErrorIs(t, readAll(iterator), exportfmt.ErrTarTooLarge)

	iterator, err = exportfmt.NewTarIterator(archive, exportfmt.WithMaxBytes(1<<20))
	require.NoError(t, err)
	require.NoError(t, readAll(iterator))
}

func TestExtractSkillBundleArchive_RejectsArchiveOverDefaultBound(t *testing.T) {
	t.Parallel()

	archive := gzipTar(t, "SKILL.md", exportfmt.MaxTarBytes+1)

	err := exportfmt.ExtractSkillBundleArchive(archive, t.TempDir())
	require.ErrorIs(t, err, exportfmt.ErrTarTooLarge)
}
