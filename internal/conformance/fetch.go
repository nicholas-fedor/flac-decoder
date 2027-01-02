// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package conformance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// Limits of a fetch.
const (
	// requestTimeout bounds each request with its response.
	requestTimeout = 10 * time.Minute
	// cacheMode is the permission of the directories that Fetch creates.
	cacheMode = 0o750
	// maxFileSize is the most bytes taken from a response. The largest file has 87 MB.
	maxFileSize = 128 << 20
)

// Errors of [Fetch].
var (
	// ErrChecksum means that a fetched file does not match its SHA-256.
	ErrChecksum = errors.New("wrong SHA-256")
	// ErrStatus means that a server does not give a file.
	ErrStatus = errors.New("no file from the server")
)

// Fetch makes sure that a cache holds files, and fetches what it lacks.
//
// A file in the cache that matches its SHA-256 stays, so a complete cache needs no request. A
// fetched file gets its own name only once its SHA-256 matches, so the cache never holds part of a
// file under that name.
//
// Parameters:
//   - ctx: cancels the requests, each of which can take up to 10 minutes.
//   - base: where the files are published, such as [BaseURL].
//   - dir: the cache, which is created when it does not exist.
//   - files: the files.
//
// Returns:
//   - int: the number of files fetched.
//   - error: [ErrChecksum], [ErrStatus], or a request or file error.
func Fetch(ctx context.Context, base, dir string, files []File) (int, error) {
	fetched := 0

	for _, file := range files {
		cached, err := file.cached(dir)
		if err != nil {
			return fetched, err
		}

		if cached {
			continue
		}

		err = file.download(ctx, base, dir)
		if err != nil {
			return fetched, fmt.Errorf("fetch %s: %w", file.Name, err)
		}

		fetched++
	}

	return fetched, nil
}

// cached reports whether a cache holds the file.
//
// Parameters:
//   - dir: the cache.
//
// Returns:
//   - bool: false when there is no such file, or one with another SHA-256.
//   - error: a file error.
func (f File) cached(dir string) (bool, error) {
	source, err := os.Open(f.Path(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("check cache: %w", err)
	}

	defer source.Close()

	hash := sha256.New()

	_, err = io.Copy(hash, source)
	if err != nil {
		return false, fmt.Errorf("check cache: %w", err)
	}

	return hex.EncodeToString(hash.Sum(nil)) == f.SHA256, nil
}

// download requests the file and stores it in a cache.
//
// Parameters:
//   - ctx: cancels the request.
//   - base: where the files are published.
//   - dir: the cache.
//
// Returns:
//   - error: [ErrChecksum], [ErrStatus], or a request or file error.
func (f File) download(ctx context.Context, base, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	address, err := url.JoinPath(base, url.PathEscape(f.Group), url.PathEscape(f.Name))
	if err != nil {
		return fmt.Errorf("build URL: %w", err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("send request: %w", err)
	}

	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("status %s: %w", response.Status, ErrStatus)
	}

	return f.store(response.Body, dir)
}

// store writes the file into a cache once its contents prove right.
//
// Parameters:
//   - contents: the contents.
//   - dir: the cache.
//
// Returns:
//   - error: [ErrChecksum], or a read or file error.
func (f File) store(contents io.Reader, dir string) error {
	path := f.Path(dir)

	err := os.MkdirAll(filepath.Dir(path), cacheMode)
	if err != nil {
		return fmt.Errorf("create cache: %w", err)
	}

	temporary, err := os.CreateTemp(filepath.Dir(path), ".fetch-*")
	if err != nil {
		return fmt.Errorf("create file: %w", err)
	}

	defer os.Remove(temporary.Name())

	hash := sha256.New()

	// Contents past the limit are cut, so their SHA-256 does not match.
	_, err = io.Copy(io.MultiWriter(temporary, hash), io.LimitReader(contents, maxFileSize))

	err = errors.Join(err, temporary.Close())
	if err != nil {
		return fmt.Errorf("write file: %w", err)
	}

	sum := hex.EncodeToString(hash.Sum(nil))
	if sum != f.SHA256 {
		return fmt.Errorf("SHA-256 %s: %w", sum, ErrChecksum)
	}

	err = os.Rename(temporary.Name(), path)
	if err != nil {
		return fmt.Errorf("store file: %w", err)
	}

	return nil
}
