#!/usr/bin/env bash
# Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
# SPDX-License-Identifier: Apache-2.0
#
# Regenerates the metadata fixtures in this directory.
# Requires ffmpeg, flac and metaflac.

set -euo pipefail
cd "$(dirname "$0")"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

ffmpeg -hide_banner -loglevel error -y -fflags +bitexact \
	-f lavfi -i "sine=frequency=440:sample_rate=44100:duration=1,volume=0.5,aformat=channel_layouts=stereo" \
	-map_metadata -1 -fflags +bitexact -flags:a +bitexact -c:a pcm_s16le "$tmp/tone.wav"

ffmpeg -hide_banner -loglevel error -y -fflags +bitexact \
	-f lavfi -i "color=c=orange:s=16x16:d=1" -frames:v 1 -flags:v +bitexact "$tmp/front.png"

ffmpeg -hide_banner -loglevel error -y -fflags +bitexact \
	-f lavfi -i "color=c=purple:s=8x4:d=1" -frames:v 1 -flags:v +bitexact "$tmp/back.png"

cat >"$tmp/disc.cue" <<'CUE'
CATALOG 1234567890123
FILE "tone.wav" WAVE
  TRACK 01 AUDIO
    ISRC ABCDE1234567
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    FLAGS PRE
    INDEX 00 00:00:30
    INDEX 01 00:00:40
CUE

# encode NAME [OPTION...] encodes one second of 16-bit stereo with every type of block that flac writes. The OPTIONs
# go to flac.
encode() {
	local name=$1
	shift

	flac --silent --force --blocksize=4096 --padding=32 --seekpoint=2x --cuesheet="$tmp/disc.cue" \
		--tag="TITLE=Tone" --tag="ARTIST=First Artist" --tag="artist=Second Artist" --tag="COMMENT=Größe = 440 Hz" \
		--picture="3|image/png|Front||$tmp/front.png" --picture="4|image/png|Back||$tmp/back.png" \
		"$@" -o "$name" "$tmp/tone.wav"
}

encode tagged.flac
encode tagged.oga --ogg --serial-number=1

# An application block of the type "test" that holds "data".
printf '\x02\x00\x00\x08testdata' >"$tmp/application"
metaflac --append --data-format=binary --block-number=0 tagged.flac <"$tmp/application"
