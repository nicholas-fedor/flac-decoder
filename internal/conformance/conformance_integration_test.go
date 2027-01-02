// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package conformance_test

import (
	"bytes"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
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

// What the test compares after seeks.
const (
	// seeks is the number of seeks in each file.
	seeks = 16
	// window is the number of samples of each channel that are compared after a seek.
	window = 5000
)

// segments is the most segments of a page when the test puts a file into Ogg. It makes pages of about 5 KiB, so most
// frames go on in the next one.
const segments = 20

// The markers around the results in the document.
const (
	// resultsStart comes before the results.
	resultsStart = "<!-- results start -->\n"
	// resultsEnd comes after the results.
	resultsEnd = "<!-- results end -->\n"
)

// outcome is what the test finds out about a file.
type outcome struct {
	// rows holds a table row for each run of frames of the same format.
	rows string
	// exact reports whether every run matches.
	exact bool
	// wrapped reports whether the file was also decoded in Ogg. That takes metadata that can be read.
	wrapped bool
}

// decoded is what a stream decodes to.
type decoded struct {
	// end is the error that ended the decode, or nil at the end of the stream.
	end error
	// samples is the number of samples of each channel.
	samples int64
	// stats counts the frames and the damage.
	stats flac.Stats
	// info is the format.
	info flac.Info
	// sum is the MD5 of the samples.
	sum [16]byte
}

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

	outcomes := make([]outcome, len(conformance.Files))

	// Cleanups run once every subtest has finished.
	t.Cleanup(func() {
		if !t.Failed() {
			record(t, outcomes)
		}
	})

	for at, file := range conformance.Files {
		t.Run(file.Group+" "+file.Name, func(t *testing.T) {
			t.Parallel()

			data, err := os.ReadFile(file.Path(dir))
			require.NoError(t, err)

			outcomes[at] = measure(t, file, data)
		})
	}
}

// measure decodes a file and compares the MD5 of its audio.
//
// Each run of frames of the same format is measured on its own.
func measure(t *testing.T, file conformance.File, data []byte) outcome {
	t.Helper()

	streams, sums := [][]byte{data}, file.Audio

	blocks, _ := metadata.Read(bytes.NewReader(data), metadata.TypeStreamInfo)

	switch {
	case len(sums) == 0:
		sums = []string{hex.EncodeToString(blocks.StreamInfo.MD5[:])}
	case len(sums) > 1:
		streams = split(t, data)
		require.Len(t, streams, len(sums))
		checkRuns(t, data, sums)
		checkRuns(t, wrap(data), sums)
	default:
	}

	var rows strings.Builder

	exact, wrapped := true, false

	for at, stream := range streams {
		got := decode(t, stream)
		result := "exact"

		pages := wrap(stream)
		if pages != nil {
			assert.Equal(t, got, decode(t, pages), "the stream differs in Ogg")

			wrapped = true
		}

		switch {
		case got.end != nil:
			result, exact = "ends with an error, "+got.end.Error(), false
		case hex.EncodeToString(got.sum[:]) != sums[at]:
			result, exact = fmt.Sprintf("differs, %d samples expected", blocks.StreamInfo.Samples), false
		default:
		}

		fmt.Fprintf(&rows, "| `%s` | %s | %d Hz | %d | %d | %d | %s |\n", file.Group, strings.TrimSuffix(file.Name, ".flac"),
			got.info.SampleRate, got.info.Channels, got.info.BitDepth, got.samples, result)
	}

	return outcome{rows: rows.String(), exact: exact, wrapped: wrapped}
}

// decode decodes a stream, and checks the seeks in it.
func decode(t *testing.T, stream []byte) decoded {
	t.Helper()

	checkSeeks(t, stream)

	decoder, err := flac.OpenStream(t.Context(), bytes.NewReader(stream))
	require.NoError(t, err)

	info := decoder.Info()
	sum, samples, err := flactest.Digest(decoder.Read, info.Channels, info.BitDepth)

	return decoded{end: err, samples: samples, stats: decoder.Stats(), info: info, sum: sum}
}

// checkRuns checks that a file whose format changes plays to its end, and compares the MD5 of the audio in each format.
//
// Parameters:
//   - t: the test.
//   - data: the contents of the file.
//   - sums: the MD5 of each run of frames of the same format.
func checkRuns(t *testing.T, data []byte, sums []string) {
	t.Helper()

	decoder, err := flac.OpenStream(t.Context(), bytes.NewReader(data))
	require.NoError(t, err)

	for at, want := range sums {
		info := decoder.Info()
		sum, _, err := flactest.Digest(decoder.Read, info.Channels, info.BitDepth)

		if at < len(sums)-1 {
			require.Equal(t, flac.ErrFormatChanged, err)
		} else {
			require.NoError(t, err)
		}

		assert.Equal(t, want, hex.EncodeToString(sum[:]), "run %d", at)
	}
}

// checkSeeks checks that the length of a file is where a decode from its start ends, and that seeks
// give the samples of that decode.
func checkSeeks(t *testing.T, stream []byte) {
	t.Helper()

	decoder, err := flac.Open(t.Context(), bytes.NewReader(stream))
	require.NoError(t, err)

	length, known := decoder.Len()
	require.True(t, known)

	channels, step := decoder.Info().Channels, (length-decoder.Position())/seeks
	buffer := make([]int32, window*channels)
	parts := map[int64][]int32{}

	for target := decoder.Position(); err == nil; {
		if at := decoder.Position(); at >= target {
			target = at + step

			var read int

			part := make([]int32, window*channels)
			read, err = decoder.Read(part)
			parts[at] = part[:read]

			continue
		}

		_, err = decoder.Read(buffer[:min(window, target-decoder.Position())*int64(channels)])
	}

	assert.Equal(t, length, decoder.Position())

	// The order of a map differs in every run, so the seeks go both ways over any distance.
	for target, part := range parts {
		require.NoError(t, decoder.Seek(t.Context(), target))
		assert.Equal(t, target, decoder.Position())

		read, _ := decoder.Read(buffer)
		assert.True(t, slices.Equal(part, buffer[:read]), "the samples differ after a seek to %d", target)
	}
}

// wrap puts a stream into Ogg, or returns nil when its metadata cannot be read.
func wrap(stream []byte) []byte {
	reader := bytes.NewReader(stream)

	_, err := metadata.Read(reader)
	if err != nil {
		return nil
	}

	start := len(stream) - reader.Len()

	return slices.Concat(flactest.OggStream{Segments: segments, Serial: 1}.Pages(stream[:start], flactest.Cut(stream[start:], frame.Size)...)...)
}

// split cuts a file into the runs of frames of the same format. The first run has the metadata.
func split(t *testing.T, data []byte) [][]byte {
	t.Helper()

	var streams [][]byte

	at, first, found := frame.Find(data, nil)
	require.True(t, found)

	start := 0

	for _, whole := range flactest.Cut(data[at:], frame.Size) {
		next, err := frame.Parse(whole)
		require.NoError(t, err)

		if next.SampleRate != first.SampleRate || next.Channels != first.Channels || next.BitDepth != first.BitDepth {
			streams = append(streams, data[start:at])
			start, first = at, next
		}

		at += len(whole)
	}

	return append(streams, data[start:])
}

// summarize counts the files that decode bit for bit, and puts the rows of every file into one table.
func summarize(outcomes []outcome) string {
	var rows strings.Builder

	files, exact, wrapped := map[bool]int{}, map[bool]int{}, 0

	for at, got := range outcomes {
		valid := conformance.Files[at].Valid()
		files[valid]++

		if got.exact {
			exact[valid]++
		}

		if got.wrapped {
			wrapped++
		}

		rows.WriteString(got.rows)
	}

	return fmt.Sprintf("%d of %d valid files and %d of %d faulty files decode bit for bit. %d files also decode to the same samples in Ogg.\n\n",
		exact[true], files[true], exact[false], files[false], wrapped) +
		"| Group | File | Sample rate | Channels | Bits | Samples | Result |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" + rows.String()
}

// record checks the results against those the document records, or with -update records them there.
//
// It runs in a cleanup, where a failure that stops the test would lose the test's report, so it
// reports failures and returns.
func record(t *testing.T, outcomes []outcome) {
	t.Helper()

	document, err := os.ReadFile(resultsPath)
	if err != nil {
		t.Errorf("read the results: %v", err)

		return
	}

	results := summarize(outcomes)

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
