// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package id generates ULID-based identifiers for security entities.
package id

import (
	"crypto/rand"
	"encoding/base32"
	"time"
)

var crockford = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

// New returns prefix + a 26-character Crockford base32 ULID whose timestamp
// component is derived from t and whose 80-bit random component comes from
// crypto/rand.
func New(prefix string, t time.Time) (string, error) {
	var raw [16]byte
	ms := uint64(t.UTC().UnixMilli())
	raw[0] = byte(ms >> 40)
	raw[1] = byte(ms >> 32)
	raw[2] = byte(ms >> 24)
	raw[3] = byte(ms >> 16)
	raw[4] = byte(ms >> 8)
	raw[5] = byte(ms)
	if _, err := rand.Read(raw[6:]); err != nil {
		return "", err
	}
	return prefix + crockford.EncodeToString(raw[:]), nil
}
