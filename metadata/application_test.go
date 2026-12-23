// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestParseApplication covers a block with data, one without and one that ends inside the
// identifier.
func TestParseApplication(t *testing.T) {
	t.Parallel()

	application, err := ParseApplication([]byte("riffWAVE"))
	require.NoError(t, err)
	assert.Equal(t, Application{ID: "riff", Data: []byte("WAVE")}, application)

	application, err = ParseApplication([]byte("test"))
	require.NoError(t, err)
	assert.Equal(t, Application{ID: "test", Data: []byte{}}, application)

	application, err = ParseApplication([]byte("tes"))
	require.ErrorIs(t, err, ErrMalformed)
	assert.Zero(t, application)
}
