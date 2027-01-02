// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import "fmt"

// PictureType says what a picture shows.
//
// A stream can hold a type that has no constant here.
type PictureType uint32

// Picture is a picture that belongs to the audio.
type Picture struct {
	// MediaType is the media type, such as "image/jpeg", or "-->" when Data is a URI.
	MediaType string
	// Description describes the picture.
	Description string
	// Data is the picture file, or its URI when MediaType is "-->".
	Data []byte
	// Type says what the picture shows.
	Type PictureType
	// Width is the width in pixels that the stream claims, or 0 when it is unknown.
	Width uint32
	// Height is the height in pixels that the stream claims, or 0 when it is unknown.
	Height uint32
	// Depth is the number of bits per pixel that the stream claims, or 0 when it is unknown.
	Depth uint32
	// Colors is the number of colors of an indexed picture, or 0 for any other picture.
	Colors uint32
}

// Picture types.
const (
	// PictureOther is a picture of no other type.
	PictureOther PictureType = iota
	// PictureFileIcon is a PNG file icon of 32 by 32 pixels.
	PictureFileIcon
	// PictureOtherFileIcon is any other file icon.
	PictureOtherFileIcon
	// PictureFrontCover is the front cover.
	PictureFrontCover
	// PictureBackCover is the back cover.
	PictureBackCover
	// PictureLinerNotes is a page of the liner notes.
	PictureLinerNotes
	// PictureMediaLabel is the label of the medium, such as a CD.
	PictureMediaLabel
	// PictureLeadArtist is the lead artist, lead performer or soloist.
	PictureLeadArtist
	// PictureArtist is an artist or performer.
	PictureArtist
	// PictureConductor is the conductor.
	PictureConductor
	// PictureBand is the band or orchestra.
	PictureBand
	// PictureComposer is the composer.
	PictureComposer
	// PictureLyricist is the lyricist or text writer.
	PictureLyricist
	// PictureLocation is the recording location.
	PictureLocation
	// PictureRecording is a picture taken during the recording.
	PictureRecording
	// PicturePerformance is a picture taken during a performance.
	PicturePerformance
	// PictureScreenCapture is a capture from a movie or video.
	PictureScreenCapture
	// PictureFish is a bright colored fish.
	PictureFish
	// PictureIllustration is an illustration.
	PictureIllustration
	// PictureArtistLogo is the logo of the band or artist.
	PictureArtistLogo
	// PicturePublisherLogo is the logo of the publisher or studio.
	PicturePublisherLogo
)

// uriMediaType is the media type of a picture that is given as a URI.
const uriMediaType = "-->"

// ParsePicture parses the body of a picture block.
//
// Parameters:
//   - body: the block's body, or the same structure in another container. Data shares its memory.
//
// Returns:
//   - Picture: the picture.
//   - error: [ErrMalformed] when body ends before the picture does.
func ParsePicture(body []byte) (Picture, error) {
	var picture Picture

	data := fields{rest: body, malformed: false}

	picture.Type = PictureType(data.uint32())
	picture.MediaType = string(data.bytes(data.uint32()))
	picture.Description = string(data.bytes(data.uint32()))
	picture.Width = data.uint32()
	picture.Height = data.uint32()
	picture.Depth = data.uint32()
	picture.Colors = data.uint32()
	picture.Data = data.bytes(data.uint32())

	if data.malformed {
		var none Picture

		return none, fmt.Errorf("parse picture block of %d bytes: %w", len(body), ErrMalformed)
	}

	return picture, nil
}

// URI returns the URI of a picture that is given as one.
//
// The URI is untrusted, so ask the user before you fetch it.
//
// Returns:
//   - string: the URI, which can be relative to that of the stream.
//   - bool: false when Data holds the picture itself.
func (p Picture) URI() (string, bool) {
	if p.MediaType != uriMediaType {
		return "", false
	}

	return string(p.Data), true
}
