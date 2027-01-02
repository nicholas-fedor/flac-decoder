// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSource checks that the bytes given grow to the whole frame, and that the end stays the end.
func TestSource(t *testing.T) {
	t.Parallel()

	source := &Source{Data: []byte("abcde"), Size: 2, given: 0}

	for _, want := range []string{"ab", "abcd", "abcde"} {
		window, err := source.More()
		require.NoError(t, err)
		assert.Equal(t, want, string(window))
	}

	for range 2 {
		_, err := source.More()
		require.Equal(t, io.EOF, err)
	}
}
