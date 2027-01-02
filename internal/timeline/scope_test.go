// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package timeline

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestScopeNeeds checks which samples a stream still needs a frame for. It has lost those before its first frame.
func TestScopeNeeds(t *testing.T) {
	t.Parallel()

	// want reports whether the stream still needs a frame for the sample.
	for name, test := range map[string]struct {
		total, sample int64
		want          bool
	}{
		"before the audio":   {900, 50, true},
		"a lost one":         {900, 100, false},
		"in the first frame": {900, 300, true},
		"the last sample":    {900, 899, true},
		"the end":            {900, 900, false},
		"an unknown length":  {0, 300, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			within := Scope{Lost: 100, Total: test.total}

			assert.Equal(t, test.want, within.Needs(Place{Sample: 300}, test.sample))
		})
	}
}

// TestScopeMisses checks when a frame with a number that goes back can start a stream that the search for the end has
// missed.
func TestScopeMisses(t *testing.T) {
	t.Parallel()

	// want reports whether the frame can start a stream that the search has missed.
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
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, test.scope.misses(numbered(test.number, 80, false)))
		})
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

	// The samples 50 to 54 are in no part. Some samples of the last part are in the foreign one too.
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
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, within.PartOf([]Part{first, last, foreign}, test.sample))
			assert.Equal(t, within.Whole(), within.PartOf(nil, test.sample), "without parts")
		})
	}

	// The stream goes on after its last part here, so only foreign frames have the sample.
	longer := within
	longer.Limit.Sample = 130
	assert.Equal(t, foreign, longer.PartOf([]Part{first, last, foreign}, 110))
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
		want := Scope{Start: start, Lost: 5, Limit: limit, Total: 800, Found: 80, proven: true, Surveyed: surveyed}

		assert.Equal(t, want, stream.Within(start, limit, 80))
	}
}
