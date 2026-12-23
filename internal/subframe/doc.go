// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package subframe decodes the subframes of a FLAC frame.
//
// A frame holds one subframe for each channel. [Decode] reads one from the frame's bits and gives
// the channel's samples as the frame stores them. Turning a side channel back into left or right
// takes both channels, so it is up to the caller.
//
// A subframe stores its samples in one of four ways:
//
//   - Constant holds one sample that repeats.
//   - Verbatim holds every sample as it is.
//   - Fixed predicts each sample from up to 4 samples before it, with coefficients the format sets.
//   - Linear predicts each sample from up to 32 samples before it, with coefficients of its own.
//
// Fixed and linear subframes store the residual, which is how far each sample is from its
// prediction.
package subframe
