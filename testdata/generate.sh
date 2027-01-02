#!/usr/bin/env bash
# Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
# SPDX-License-Identifier: Apache-2.0
#
# Regenerates the fixtures in this directory.
# Requires ffmpeg and flac.

set -euo pipefail
cd "$(dirname "$0")"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# channels WAVE FREQUENCY... prints an expression with a channel for each FREQUENCY in Hz. It puts the
# frequency in the place of FREQ in WAVE, and adds a little noise.
channels() {
	local wave=$1 expression="" at=0
	shift

	for frequency in "$@"; do
		expression+="${expression:+|}${wave//FREQ/$frequency}+0.01*(random($at)-0.5)"
		at=$((at + 1))
	done

	echo "$expression"
}

# encode NAME RATE FORMAT DURATION EXPRESSION [OPTION...] encodes audio. The OPTIONs go to flac. The audio stays in
# NAME.wav in the temporary directory.
encode() {
	local name=$1 rate=$2 format=$3 duration=$4 expression=$5
	shift 5

	ffmpeg -hide_banner -loglevel error -y -fflags +bitexact \
		-f lavfi -i "aevalsrc=$expression:s=$rate:d=$duration" \
		-map_metadata -1 -fflags +bitexact -flags:a +bitexact -c:a "$format" "$tmp/$name.wav"

	flac --silent --force --best "$@" --no-padding --no-seektable -o "$name.flac" "$tmp/$name.wav"
}

chord="0.4*sin(2*PI*FREQ*t)+0.2*sin(2*PI*220*t)"
# A period of 32 samples is best predicted from as many samples.
sawtooth="0.6*mod(t*FREQ\\,1)-0.3"

encode mono-8 22050 pcm_u8 0.4 "$(channels "$chord" 440)"
encode stereo-16 44100 pcm_s16le 0.5 "$(channels "$chord" 440 445)"
encode stereo-24 96000 pcm_s24le 0.2 "$(channels "$chord" 440 445)"
encode stereo-32 48000 pcm_s32le 0.1 "$(channels "$chord" 440 445)"
encode surround-16 48000 pcm_s16le 0.1 "$(channels "$chord" 440 445 450 110 460 465)"
encode order-32 44100 pcm_s16le 0.3 "$(channels "$sawtooth" 1380 1385)" --lax --max-lpc-order=32

# The same audio in Ogg, once with the pages of flac and once with those of ffmpeg.
flac --silent --force --best --no-padding --no-seektable --ogg --serial-number=1 \
	-o stereo-16-flac.oga "$tmp/stereo-16.wav"
ffmpeg -hide_banner -loglevel error -y -i stereo-16.flac -map_metadata -1 -fflags +bitexact -c:a copy \
	stereo-16-ffmpeg.oga
