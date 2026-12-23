// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Command fetch fills a cache with the FLAC decoder testbench, which the conformance test reads
// from the directory that FLAC_DECODER_CONFORMANCE names.
//
//	go run ./internal/conformance/fetch -dir DIR
//
// A complete cache needs no network.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/nicholas-fedor/flac-decoder/internal/conformance"
)

// Exit codes.
const (
	// exitFailure reports a failed fetch.
	exitFailure = 1
	// exitUsage reports bad flags.
	exitUsage = 2
)

// main fetches the files and exits with the outcome.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)

	stop()
	os.Exit(code)
}

// run parses the flags and fills the cache.
//
// Parameters:
//   - ctx: cancels the fetch.
//   - args: the arguments after the command's name.
//   - stdout: where the outcome goes.
//   - stderr: where errors and usage go.
//
// Returns:
//   - int: 0 on success, 1 when the fetch fails, 2 for bad flags.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("fetch", flag.ContinueOnError)
	flags.SetOutput(stderr)

	dir := flags.String("dir", "", "the cache to fill")
	base := flags.String("url", conformance.BaseURL, "where the files are published")

	err := flags.Parse(args)
	if err != nil {
		return exitUsage
	}

	if *dir == "" || flags.NArg() > 0 {
		_, _ = fmt.Fprintln(stderr, "fetch: -dir names the cache, and no arguments follow the flags")

		return exitUsage
	}

	fetched, err := conformance.Fetch(ctx, *base, *dir, conformance.Files)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "fetch:", err)

		return exitFailure
	}

	_, _ = fmt.Fprintf(stdout, "conformance files ready in %s, %d fetched\n", *dir, fetched)

	return 0
}
