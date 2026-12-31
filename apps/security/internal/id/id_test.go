// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package id

import (
	"strings"
	"testing"
	"time"
)

func TestNewULID(t *testing.T) {
	base := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	first, err := New("adv_", base)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first, "adv_") || len(first) != len("adv_")+26 {
		t.Fatalf("id = %q", first)
	}
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	for _, r := range first[len("adv_"):] {
		if !strings.ContainsRune(alphabet, r) {
			t.Fatalf("id %q contains non-Crockford character %q", first, r)
		}
	}
	// IDs generated later at millisecond precision sort after earlier ones
	// because the timestamp is the ULID prefix.
	later, err := New("adv_", base.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if later <= first {
		t.Fatalf("later id %q should sort after %q", later, first)
	}
	seen := map[string]bool{first: true}
	for i := 0; i < 100; i++ {
		generated, err := New("rule_", base)
		if err != nil {
			t.Fatal(err)
		}
		if seen[generated] {
			t.Fatalf("duplicate id generated: %q", generated)
		}
		seen[generated] = true
	}
}
