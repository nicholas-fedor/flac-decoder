// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestScopeNeeds checks which samples a stream still needs a frame for. Silence stands for those before the first frame.
func TestScopeNeeds(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		total, sample int64
		want          bool
	}{
		"before the audio":   {900, 50, true},
		"in the silence":     {900, 100, false},
		"in the first frame": {900, 300, true},
		"the last sample":    {900, 899, true},
		"the end":            {900, 900, false},
		"an unknown length":  {0, 300, false},
	} {
		within := Scope{Start: Place{Sample: 100}, Total: test.total}

		assert.Equal(t, test.want, within.Needs(Place{Sample: 300}, test.sample), name)
	}
}

// TestScopeMisses checks when a frame with a number that goes back can start a stream that the search for the end has
// missed.
func TestScopeMisses(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		number int64
		scope  Scope
		want   bool
	}{
		"the end is known":           {0, Scope{Found: 80, Limit: Place{Sample: 900}}, true},
		"another number":             {3, Scope{Found: 80, Limit: Place{Sample: 900}}, false},
		"the end is not known":       {0, Scope{Limit: Place{Sample: 900}}, false},
		"all headers have shown it":  {0, Scope{Found: 80, Limit: Place{Sample: 900}, Surveyed: true}, false},
		"STREAMINFO confirms it":     {0, Scope{Found: 80, Limit: Place{Sample: 900}, Total: 900}, false},
		"STREAMINFO says otherwise":  {0, Scope{Found: 80, Limit: Place{Sample: 900}, Total: 800}, true},
		"an empty stream, no length": {0, Scope{Found: 80}, true},
	} {
		assert.Equal(t, test.want, test.scope.misses(numbered(test.number, 80, false)), name)
	}
}

// TestScopePartOf checks which part a sample is searched in.
func TestScopePartOf(t *testing.T) {
	t.Parallel()

	start, limit := Place{Offset: 0, Sample: 10}, Place{Offset: 900, Sample: 100}
	first := Part{Low: start, High: Place{Offset: 300, Sample: 50}, Before: start}
	last := Part{Low: Place{Offset: 600, Sample: 55}, High: limit, Before: Place{Offset: 590, Sample: 119}}
	foreign := Part{Low: Place{Offset: 300, Sample: 90}, High: Place{Offset: 600, Sample: 120}, Before: Place{Offset: 290, Sample: 49}}
	within := Scope{Start: start, Limit: limit}

	for name, test := range map[string]struct {
		sample int64
		want   Part
	}{
		"before the audio":     {5, within.Whole()},
		"the start":            {10, first},
		"the end of the first": {49, first},
		"a gap":                {50, last},
		"the start of another": {55, last},
		"one that comes twice": {95, last},
		"the end":              {100, last},
	} {
		assert.Equal(t, test.want, within.PartOf([]Part{first, last, foreign}, test.sample), name)
		assert.Equal(t, within.Whole(), within.PartOf(nil, test.sample), "%s, without parts", name)
	}

	// The stream goes on after its last part here, so only foreign frames have the sample.
	within.Limit.Sample = 130
	assert.Equal(t, foreign, within.PartOf([]Part{first, last, foreign}, 110))
}

// TestScopeWhole checks that the whole scope starts with the audio and ends at the limit.
func TestScopeWhole(t *testing.T) {
	t.Parallel()

	start, limit := Place{Offset: 100, Sample: 5}, Place{Offset: 900, Sample: 700}
	within := Scope{Start: start, Limit: limit}

	assert.Equal(t, Part{Low: start, High: limit, Before: start}, within.Whole())
}

// TestScopeWithin checks that a search inside some of the frames keeps what is known of the length.
func TestScopeWithin(t *testing.T) {
	t.Parallel()

	start, limit := Place{Offset: 100, Sample: 5}, Place{Offset: 900, Sample: 700}

	for _, surveyed := range []bool{false, true} {
		stream := Scope{Limit: Place{Offset: 5000}, Total: 800, Found: 1, Surveyed: surveyed}
		want := Scope{Start: start, Limit: limit, Total: 800, Found: 80, proven: true, Surveyed: surveyed}

		assert.Equal(t, want, stream.Within(start, limit, 80))
	}
}
