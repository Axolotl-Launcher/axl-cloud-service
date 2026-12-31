// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package blob implements the assets domain: manifest-backed artifact storage
// under DIST_ROOT, streaming downloads into a staging directory, atomic
// installation, retention pruning, revocation and deletion.
package blob

import "fmt"

// Error is a domain error carrying the HTTP status and shared envelope code
// used by the API layer.
type Error struct {
	Status  int
	Code    string
	Message string
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e == nil {
		return "<nil blob error>"
	}
	return fmt.Sprintf("%s (%d): %s", e.Code, e.Status, e.Message)
}

func newError(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

func errInvalid(message string) *Error {
	return newError(400, "invalid_request", message)
}

func errDownloadFailed(message string) *Error {
	return newError(502, "download_failed", message)
}

func errChecksumMismatch(message string) *Error {
	return newError(422, "checksum_mismatch", message)
}

func errSizeMismatch(message string) *Error {
	return newError(422, "size_mismatch", message)
}

func errConflict(message string) *Error {
	return newError(409, "conflict", message)
}

func errTooLarge(message string) *Error {
	return newError(413, "too_large", message)
}
