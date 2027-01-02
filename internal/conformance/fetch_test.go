// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package conformance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// contents maps the path of each file on the test server to what it holds.
var contents = map[string]string{
	"/base/subset/01 - first, 50%.flac": "first",
	"/base/faulty/02 - second.flac":     "second",
}

// listed returns the files on the test server.
func listed() []File {
	return []File{
		{Group: "subset", Name: "01 - first, 50%.flac", SHA256: sum("first"), Audio: nil},
		{Group: "faulty", Name: "02 - second.flac", SHA256: sum("second"), Audio: nil},
	}
}

// sum returns the SHA-256 of a text in hexadecimal.
func sum(text string) string {
	hash := sha256.Sum256([]byte(text))

	return hex.EncodeToString(hash[:])
}

// serve starts a server that holds the files, and returns its address and a count of its requests.
func serve(t *testing.T) (string, *atomic.Int64) {
	t.Helper()

	requests := new(atomic.Int64)

	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, request *http.Request) {
		requests.Add(1)

		text, ok := contents[request.URL.Path]
		if !ok {
			http.NotFound(out, request)

			return
		}

		_, _ = out.Write([]byte(text))
	}))
	t.Cleanup(server.Close)

	return server.URL + "/base", requests
}

// TestFetch checks that an empty cache gets every file, that a complete one sends no request, and
// that a damaged file is fetched again.
func TestFetch(t *testing.T) {
	t.Parallel()

	base, requests := serve(t)
	dir := filepath.Join(t.TempDir(), "cache")

	fetched, err := Fetch(t.Context(), base, dir, listed())
	require.NoError(t, err)
	assert.Equal(t, 2, fetched)

	data, err := os.ReadFile(filepath.Join(dir, "subset", "01 - first, 50%.flac"))
	require.NoError(t, err)
	assert.Equal(t, "first", string(data))

	fetched, err = Fetch(t.Context(), base, dir, listed())
	require.NoError(t, err)
	assert.Zero(t, fetched)
	assert.Equal(t, int64(2), requests.Load())

	damaged := listed()[1].Path(dir)
	require.NoError(t, os.WriteFile(damaged, []byte("secone"), 0o600))

	fetched, err = Fetch(t.Context(), base, dir, listed())
	require.NoError(t, err)
	assert.Equal(t, 1, fetched)

	data, err = os.ReadFile(damaged)
	require.NoError(t, err)
	assert.Equal(t, "second", string(data))
}

// TestFetchErrors checks each way a file can fail, and that the cache then holds no part of it.
func TestFetchErrors(t *testing.T) {
	t.Parallel()

	base, _ := serve(t)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	// want is the error of Fetch, or nil when any error will do.
	tests := []struct {
		name string
		ctx  context.Context //nolint:containedctx // Each case has its own.
		base string
		file File
		want error
	}{
		{"wrong contents", t.Context(), base, File{Group: "faulty", Name: "02 - second.flac", SHA256: sum("x"), Audio: nil}, ErrChecksum},
		{"missing file", t.Context(), base, File{Group: "faulty", Name: "03", SHA256: sum("x"), Audio: nil}, ErrStatus},
		{"canceled", canceled, base, listed()[0], context.Canceled},
		{"address that does not parse", t.Context(), "http://%zz", listed()[0], nil},
		{"address without a scheme", t.Context(), "nowhere", listed()[0], nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()

			fetched, err := Fetch(tt.ctx, tt.base, dir, []File{tt.file})
			require.Error(t, err)
			assert.Zero(t, fetched)

			if tt.want != nil {
				require.ErrorIs(t, err, tt.want)
			}

			// The pattern also matches hidden files, such as a temporary one.
			held, err := filepath.Glob(filepath.Join(dir, "*", "*"))
			require.NoError(t, err)
			assert.Empty(t, held)
		})
	}
}

// TestFetchCache checks a cache whose files cannot be read or written.
func TestFetchCache(t *testing.T) {
	t.Parallel()

	base, _ := serve(t)
	file := listed()[0]

	// A directory has the name of the file.
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(file.Path(dir), 0o700))

	_, err := Fetch(t.Context(), base, dir, []File{file})
	require.Error(t, err)

	// A file has the name of the group.
	dir = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "subset"), nil, 0o600))

	_, err = Fetch(t.Context(), base, dir, []File{file})
	require.Error(t, err)
}
