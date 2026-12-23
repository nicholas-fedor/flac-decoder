// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flac

import (
	"bytes"
	"context"
	"io"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicholas-fedor/flac-decoder/internal/flactest"
	"github.com/nicholas-fedor/flac-decoder/internal/ogg"
)

// TestFindHeader checks the search for a header across reads of one byte, up to a header that the
// stream ends inside.
func TestFindHeader(t *testing.T) {
	t.Parallel()

	head := noise(1, 1, 16, 16).frame(5)
	size := len(head) - 2 - 1 - 32
	stream := slices.Concat([]byte{0xff, 0xf8, 0x00}, head[:size], []byte{0xff, 0xf8, 0x79})
	input := newSource(iotest.OneByteReader(bytes.NewReader(stream)))

	header, err := input.findHeader(t.Context(), unknown)
	require.NoError(t, err)
	assert.Equal(t, int64(5), header.Number)
	assert.Equal(t, size, header.Size)
	assert.Equal(t, head[:size], input.buffer.Bytes())

	input.pass(1)

	_, err = input.findHeader(t.Context(), unknown)
	require.Equal(t, io.ErrUnexpectedEOF, err)
	assert.Equal(t, []byte{0xff, 0xf8, 0x79}, input.buffer.Bytes())
}

// TestFindHeaderUntil checks that a search ends before a header that starts too late, and that it does
// not read further.
func TestFindHeaderUntil(t *testing.T) {
	t.Parallel()

	stream := append(make([]byte, 2*readSize), noise(1, 1, 16, 16).frame(5)...)

	for until, want := range map[int64]error{1: io.EOF, 2 * readSize: io.EOF, 2*readSize + 1: nil} {
		input := newSource(bytes.NewReader(stream))

		_, err := input.findHeader(t.Context(), until)
		require.Equal(t, want, err)
		assert.LessOrEqual(t, input.offset, until+readSize)
	}
}

// TestFindHeaderErrors checks that a search ends with a read error or with the context.
func TestFindHeaderErrors(t *testing.T) {
	t.Parallel()

	_, err := newSource(iotest.ErrReader(errBroken)).findHeader(t.Context(), unknown)
	require.ErrorIs(t, err, errBroken)

	ctx, cancel := context.WithCancel(t.Context())

	input := newSource(readerFunc(func(buffer []byte) (int, error) {
		cancel()

		return len(buffer), nil
	}))

	_, err = input.findHeader(ctx, unknown)
	require.ErrorIs(t, err, context.Canceled)
}

// TestFindHeaderUntilPage checks that a search does not read a page from an offset on, unless a header goes on there.
func TestFindHeaderUntilPage(t *testing.T) {
	t.Parallel()

	head := string(noise(1, 1, 16, 16).header(0).Bytes())
	start := flactest.OggPacket(flacSerial, 0, "\xff\xf8")
	until := int64(len(start))

	for cut, want := range []error{io.EOF, nil, nil} {
		// The page ends after the first bytes of the header.
		before := flactest.OggPacket(flacSerial, 0, "\x00\x00"[cut:]+head[:cut])
		input := newSource(bytes.NewReader(slices.Concat(before, flactest.OggPacket(flacSerial, flactest.OggContinued, head[cut:]))))

		input.pages = ogg.NewReader(&input.input, start, -until)

		_, err := input.findHeader(t.Context(), until)
		assert.Equal(t, want, err, "%d bytes", cut)
	}
}

// TestLook checks what a search comes to first, and how many bytes it passes over when one more read can complete
// it.
func TestLook(t *testing.T) {
	t.Parallel()

	head := noise(1, 1, 16, 16).header(0).Bytes()
	marker := []byte(flactest.Marker + "\x00\x00\x00\x22")
	page := []byte("OggS\x00")

	tests := []struct {
		name    string
		data    []byte
		skipped int
		next    landmark
	}{
		{"nothing", []byte("other"), 2, landmarkNone},
		{"header", slices.Concat([]byte("ab"), head), 2, landmarkHeader},
		{"cut header", slices.Concat([]byte("other"), head[:4]), 2, landmarkCut},
		{"marker", slices.Concat([]byte("ab"), marker, page, head), 2, landmarkMarker},
		{"page", slices.Concat([]byte("ab"), page, marker, head), 2, landmarkPage},
		{"header before both", slices.Concat(head, page, marker), 0, landmarkHeader},
		{"start of a marker", []byte("other fLa"), 6, landmarkNone},
		{"marker without STREAMINFO", []byte("other bytes fLaC\x00"), 12, landmarkNone},
		{"start of a page", []byte("other bytes OggS"), 12, landmarkNone},
		{"start of a page and a marker", []byte("other bytes OggSfLaC"), 16, landmarkNone},
	}

	for _, tt := range tests {
		input := newSource(nil)
		input.markers = true
		input.buffer.Write(tt.data)

		skipped, _, next := input.look()
		assert.Equal(t, tt.next, next, tt.name)
		assert.Equal(t, tt.skipped, skipped, tt.name)
	}

	input := newSource(nil)
	input.buffer.Write(slices.Concat(page, marker, head))
	input.Unwrap(nil)
	input.buffer.Write(slices.Concat(marker, page, head))

	skipped, _, next := input.look()
	assert.Equal(t, landmarkHeader, next, "neither counts inside an Ogg stream whose start is known")
	assert.Equal(t, len(page)+len(marker), skipped)
}
