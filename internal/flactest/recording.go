// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package flactest

import "slices"

// Recording is the audio part of a stream.
type Recording struct {
	// Frames holds the bytes of each frame. The builders here leave no spare capacity in it. A slice past the last
	// frame then panics in place of giving empty ones.
	Frames [][]byte
	// Samples holds the samples of all frames as a decoder gives them.
	Samples []int32
}

// variableFrames is the number of frames of a recording with many block sizes.
const variableFrames = 300

// bareBitDepth is the bit depth of a recording whose frames leave it to STREAMINFO.
const bareBitDepth = 15

// seedShift is the shift of the seed of a recording in the seeds of its frames. The low bits hold the number of the
// frame.
const seedShift = 32

// BareRecording returns stereo noise with 15 bits per sample. Its frames leave the sample rate and the bit depth to
// STREAMINFO.
//
// Parameters:
//   - seed: the seed of the noise.
//   - frames: the number of frames.
//   - size: the number of samples in each channel of a frame.
//
// Returns:
//   - *Recording: the recording.
func BareRecording(seed uint64, frames, size int) *Recording {
	made := &Recording{Frames: make([][]byte, 0, frames), Samples: nil}

	for number := range uint64(frames) { //nolint:gosec // The number of frames is not negative.
		samples := Noise(seed<<seedShift+number, stereoChannels, size, bareBitDepth)
		header := samples.Header(number)

		header.SampleRate = 0

		made.Add(samples, header)
	}

	return made
}

// FixedRecording returns 16-bit noise in frames of the same size.
//
// Parameters:
//   - seed: the seed of the noise.
//   - channels: the number of channels.
//   - frames: the number of frames.
//   - size: the number of samples in each channel of a frame.
//
// Returns:
//   - *Recording: the recording.
func FixedRecording(seed uint64, channels, frames, size int) *Recording {
	made := &Recording{Frames: make([][]byte, 0, frames), Samples: nil}

	for number := range uint64(frames) { //nolint:gosec // The number of frames is not negative.
		samples := Noise(seed<<seedShift+number, channels, size, usualBitDepth)

		made.Add(samples, samples.Header(number))
	}

	return made
}

// VariableRecording returns 16-bit stereo noise in 300 frames of 100 to 598 samples, whose numbers count samples.
//
// Parameters:
//   - marked: the blocking strategy bit. Old encoders left it clear.
//
// Returns:
//   - *Recording: the recording.
func VariableRecording(marked bool) *Recording {
	made := &Recording{Frames: make([][]byte, 0, variableFrames), Samples: nil}

	for at := range variableFrames {
		size := 100 + at*7%500 //nolint:mnd // The sizes only have to differ.
		samples := Noise(uint64(at), stereoChannels, size, usualBitDepth)
		header := samples.Header(uint64(len(made.Samples) / stereoChannels))

		header.Variable = marked

		made.Add(samples, header)
	}

	return made
}

// Add puts a frame with verbatim subframes at the end.
//
// Parameters:
//   - samples: the samples of the frame.
//   - header: the header of the frame.
func (r *Recording) Add(samples Samples, header Header) {
	r.Frames = append(r.Frames, header.Frame(samples.Subframes()))
	r.Samples = append(r.Samples, samples.Interleaved()...)
}

// From returns the bytes from a frame onward.
//
// Parameters:
//   - index: the index of the frame.
//
// Returns:
//   - []byte: the bytes.
func (r *Recording) From(index int) []byte {
	return r.Part(index, len(r.Frames))
}

// Part returns the bytes of some of the frames.
//
// Parameters:
//   - from: the index of the first frame.
//   - to: the index of the frame after the last one.
//
// Returns:
//   - []byte: the bytes.
func (r *Recording) Part(from, to int) []byte {
	return slices.Concat(r.Frames[from:to]...)
}

// Cut cuts audio into its frames.
//
// Parameters:
//   - audio: the bytes from the first frame on.
//   - size: returns the size of the frame that some bytes start with, and whether another one follows it.
//
// Returns:
//   - [][]byte: the frames. The last one holds all of the bytes that are left.
func Cut(audio []byte, size func(audio []byte) (int, bool)) [][]byte {
	var frames [][]byte

	for {
		count, more := size(audio)
		if !more {
			return append(frames, audio)
		}

		frames, audio = append(frames, audio[:count]), audio[count:]
	}
}

// Damaged returns a copy of a frame or an Ogg page with another last byte, so its checksum is wrong.
//
// Parameters:
//   - whole: the frame or the page.
//
// Returns:
//   - []byte: the copy.
func Damaged(whole []byte) []byte {
	out := slices.Clone(whole)

	out[len(out)-1] ^= 1

	return out
}
