// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package conformance_test

import (
	"bytes"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder"
	"github.com/nicholas-fedor/flac-decoder/frame"
	"github.com/nicholas-fedor/flac-decoder/internal/conformance"
	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/metadata"
)

// resultsPath is the document that records the results.
const resultsPath = "../../docs/conformance.md"

// The markers around the results in the document.
const (
	// resultsStart comes before the results.
	resultsStart = "<!-- results start -->\n"
	// resultsEnd comes after the results.
	resultsEnd = "<!-- results end -->\n"
)

// update rewrites the results in the document instead of checking them.
var update = flag.Bool("update", false, "rewrite the results in docs/conformance.md")

// TestConformance decodes every file in the cache that FLAC_DECODER_CONFORMANCE names, and checks
// the outcome against what docs/conformance.md records.
//
// With -update it records the outcome there instead. A file missing from the cache fails the test.
func TestConformance(t *testing.T) {
	t.Parallel()

	dir := os.Getenv("FLAC_DECODER_CONFORMANCE")
	if dir == "" {
		t.Skip("FLAC_DECODER_CONFORMANCE names no cache of the testbench")
	}

	rows := make([]string, len(conformance.Files))
	matches := new(atomic.Int64)

	// Cleanups run once every subtest has finished.
	t.Cleanup(func() {
		if !t.Failed() {
			record(t, rows, matches.Load())
		}
	})

	for at, file := range conformance.Files {
		t.Run(file.Group+" "+file.Name, func(t *testing.T) {
			t.Parallel()

			data, err := os.ReadFile(file.Path(dir))
			require.NoError(t, err)

			row, exact := measure(t, file, data)

			rows[at] = row

			if exact {
				matches.Add(1)
			}
		})
	}
}

// measure decodes a file and compares the MD5 of its audio.
//
// It returns a table row for each run of frames of the same format, and whether every run matches.
func measure(t *testing.T, file conformance.File, data []byte) (string, bool) {
	t.Helper()

	streams, sums := [][]byte{data}, file.Audio

	blocks, _ := metadata.Read(bytes.NewReader(data), metadata.TypeStreamInfo)

	switch {
	case len(sums) == 0:
		sums = []string{hex.EncodeToString(blocks.StreamInfo.MD5[:])}
	case len(sums) > 1:
		streams = split(t, data)
		require.Len(t, streams, len(sums))
	default:
	}

	var rows strings.Builder

	exact := true

	for at, stream := range streams {
		decoder, err := flac.OpenStream(t.Context(), bytes.NewReader(stream))
		require.NoError(t, err)

		info := decoder.Info()
		sum, samples, err := flactest.Digest(decoder.Read, info.Channels, info.BitDepth)
		result := "exact"

		switch {
		case err != nil:
			result, exact = "ends with an error, "+err.Error(), false
		case hex.EncodeToString(sum[:]) != sums[at]:
			result, exact = fmt.Sprintf("differs, %d samples expected", blocks.StreamInfo.Samples), false
		default:
		}

		fmt.Fprintf(&rows, "| `%s` | %s | %d Hz | %d | %d | %d | %s |\n", file.Group, strings.TrimSuffix(file.Name, ".flac"),
			info.SampleRate, info.Channels, info.BitDepth, samples, result)
	}

	return rows.String(), exact
}

// split cuts a file into the runs of frames of the same format. The first run has the metadata.
func split(t *testing.T, data []byte) [][]byte {
	t.Helper()

	var streams [][]byte

	at, first, found := frame.Find(data, nil)
	require.True(t, found)

	for start := 0; ; {
		size, more := frame.Size(data[at:])
		if !more {
			return append(streams, data[start:])
		}

		at += size

		next, err := frame.Parse(data[at:])
		require.NoError(t, err)

		if next.SampleRate != first.SampleRate || next.Channels != first.Channels || next.BitDepth != first.BitDepth {
			streams = append(streams, data[start:at])
			start, first = at, next
		}
	}
}

// record checks the results against those the document records, or with -update records them there.
//
// It runs in a cleanup, where a failure that stops the test would lose the test's report, so it
// reports failures and returns.
func record(t *testing.T, rows []string, matches int64) {
	t.Helper()

	document, err := os.ReadFile(resultsPath)
	if err != nil {
		t.Errorf("read the results: %v", err)

		return
	}

	results := fmt.Sprintf("%d of %d files decode bit for bit.\n\n", matches, len(rows)) +
		"| Group | File | Sample rate | Channels | Bits | Samples | Result |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" + strings.Join(rows, "")

	before, rest, started := strings.Cut(string(document), resultsStart)
	recorded, after, ended := strings.Cut(rest, resultsEnd)

	if !assert.True(t, started && ended, "the markers of the results are missing") {
		return
	}

	if !*update {
		assert.Equal(t, recorded, results, "the results changed: rerun the test with -update")

		return
	}

	err = os.WriteFile(resultsPath, []byte(before+resultsStart+results+resultsEnd+after), 0o600)
	if err != nil {
		t.Errorf("record the results: %v", err)
	}
}
