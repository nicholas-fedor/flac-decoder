#!/usr/bin/env bash
# Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
# SPDX-License-Identifier: Apache-2.0
#
# Regenerates the frame fixtures in this directory.
# Requires ffmpeg and flac.

set -euo pipefail
cd "$(dirname "$0")"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

ffmpeg -hide_banner -loglevel error -y -fflags +bitexact \
	-f lavfi -i "sine=frequency=440:sample_rate=44100:duration=0.5,volume=0.5,aformat=channel_layouts=stereo" \
	-map_metadata -1 -fflags +bitexact -flags:a +bitexact -c:a pcm_s16le "$tmp/tone.wav"

# 22050 samples of 16-bit stereo in blocks of 4096, so the last block holds 1570.
flac --silent --force --blocksize=4096 --no-padding --no-seektable -o tone.flac "$tmp/tone.wav"
