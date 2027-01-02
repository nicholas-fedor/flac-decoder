// Copyright (c) Nicholas Fedor 2027 <nick@nickfedor.com>
// SPDX-License-Identifier: Apache-2.0

package metadata

import "fmt"

// Application holds data that belongs to an application.
type Application struct {
	// ID is the four bytes that identify the application, such as "riff".
	ID string
	// Data is the application's data.
	Data []byte
}

// applicationIDSize is the size of an application's identifier in bytes.
const applicationIDSize = 4

// ParseApplication parses the body of an application block.
//
// Parameters:
//   - body: the block's body, which Data shares.
//
// Returns:
//   - Application: the identifier and the data.
//   - error: [ErrMalformed] when body ends before the identifier does.
func ParseApplication(body []byte) (Application, error) {
	if len(body) < applicationIDSize {
		var none Application

		return none, fmt.Errorf("parse application block of %d bytes: %w", len(body), ErrMalformed)
	}

	return Application{ID: string(body[:applicationIDSize]), Data: body[applicationIDSize:]}, nil
}
