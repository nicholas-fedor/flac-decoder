#!/usr/bin/env bash
# Copyright (c) Nicholas Fedor 2026 <nick@nickfedor.com>
# SPDX-License-Identifier: Apache-2.0
#
# Regenerates the fixtures in this directory.
# Requires ffmpeg and flac.

set -euo pipefail
cd "$(dirname "$0")"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# encode NAME RATE FORMAT DURATION CHANNEL... encodes a chord with a little noise. Each CHANNEL is a
# frequency in Hz.
encode() {
	local name=$1 rate=$2 format=$3 duration=$4
	shift 4

	local expression="" at=0
	for frequency in "$@"; do
		expression+="${expression:+|}0.4*sin(2*PI*$frequency*t)+0.2*sin(2*PI*220*t)+0.01*(random($at)-0.5)"
		at=$((at + 1))
	done

	ffmpeg -hide_banner -loglevel error -y -fflags +bitexact \
		-f lavfi -i "aevalsrc=$expression:s=$rate:d=$duration" \
		-map_metadata -1 -fflags +bitexact -flags:a +bitexact -c:a "$format" "$tmp/$name.wav"

	flac --silent --force --best --no-padding --no-seektable -o "$name.flac" "$tmp/$name.wav"
}

encode mono-8 22050 pcm_u8 0.4 440
encode stereo-16 44100 pcm_s16le 0.5 440 445
encode stereo-24 96000 pcm_s24le 0.2 440 445
encode stereo-32 48000 pcm_s32le 0.1 440 445
encode surround-16 48000 pcm_s16le 0.1 440 445 450 110 460 465
