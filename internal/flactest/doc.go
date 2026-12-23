// Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

// Package flactest builds FLAC bitstreams for tests.
//
// It builds frame headers, frames and metadata blocks. It encodes from its own field definitions,
// so the parsers are not checked against themselves.
package flactest
