// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package signing

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"log/slog"
	"strings"
	"testing"
)

func testSeed(t *testing.T, fill byte) []byte {
	t.Helper()
	seed := bytes.Repeat([]byte{fill}, ed25519.SeedSize)
	return seed
}

func TestParseSeedString(t *testing.T) {
	seed := testSeed(t, 0x11)
	hexSeed := hex.EncodeToString(seed)
	if parsed, err := ParseSeedString(hexSeed); err != nil || !bytes.Equal(parsed, seed) {
		t.Fatalf("hex parse: seed=%x err=%v", parsed, err)
	}
	if parsed, err := ParseSeedString(strings.ToUpper(hexSeed)); err != nil || !bytes.Equal(parsed, seed) {
		t.Fatalf("uppercase hex parse: seed=%x err=%v", parsed, err)
	}
	rawURL := base64.RawURLEncoding.EncodeToString(seed)
	if parsed, err := ParseSeedString(rawURL); err != nil || !bytes.Equal(parsed, seed) {
		t.Fatalf("base64url parse: seed=%x err=%v", parsed, err)
	}
	paddedURL := base64.URLEncoding.EncodeToString(seed)
	if parsed, err := ParseSeedString("  " + paddedURL + "\n"); err != nil || !bytes.Equal(parsed, seed) {
		t.Fatalf("padded base64url parse: seed=%x err=%v", parsed, err)
	}
	bad := []string{
		"",
		"   ",
		"abcd",
		strings.Repeat("zz", 32),
		hex.EncodeToString(seed[:31]),
		base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xff}, 33)),
		"+" + base64.StdEncoding.EncodeToString(seed)[1:],
	}
	for _, raw := range bad {
		if _, err := ParseSeedString(raw); err == nil {
			t.Errorf("ParseSeedString(%q) should fail", raw)
		}
	}
}

func TestDeriveKeyIDAndSigner(t *testing.T) {
	seedA := testSeed(t, 0x22)
	seedB := testSeed(t, 0x33)
	signerA, err := NewSigner(seedA, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	signerB, err := NewSigner(seedA, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if signerA.KeyID() != signerB.KeyID() || !strings.HasPrefix(signerA.KeyID(), "key-") || len(signerA.KeyID()) != len("key-")+8 {
		t.Fatalf("derived key id = %q, want stable key-<8 hex>", signerA.KeyID())
	}
	if signerA.KeyID() != DeriveKeyID(signerA.PublicKey()) {
		t.Fatal("KeyID does not match DeriveKeyID(PublicKey())")
	}
	explicit, err := NewSigner(seedA, "prod-2027", nil)
	if err != nil || explicit.KeyID() != "prod-2027" {
		t.Fatalf("explicit key id: id=%q err=%v", explicit.KeyID(), err)
	}
	if _, err := NewSigner(seedA[:31], "", nil); err == nil {
		t.Fatal("short seed should fail")
	}
	if _, err := NewSigner(seedA, "bad key id!", nil); err == nil {
		t.Fatal("malformed explicit key id should fail")
	}
	if signerA.IsEphemeral() {
		t.Fatal("persistent signer must not be ephemeral")
	}

	// Key rotation: signerB signs, signerA verifies via previous public keys.
	prev := map[string]ed25519.PublicKey{signerA.KeyID(): signerA.PublicKey()}
	rotated, err := NewSigner(seedB, "new-1", prev)
	if err != nil {
		t.Fatal(err)
	}
	if rotated.KeyID() == signerA.KeyID() {
		t.Fatal("rotated key id should differ")
	}
	response, err := rotated.SignDocument(map[string]any{"key_id": rotated.KeyID(), "value": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := rotated.VerifyFeed(response); err != nil {
		t.Fatalf("rotated signer verify: %v", err)
	}
	// A signer that knows the old key id as a previous key can verify.
	verifier, err := NewSigner(testSeed(t, 0x44), "new-2", map[string]ed25519.PublicKey{rotated.KeyID(): rotated.PublicKey()})
	if err != nil {
		t.Fatal(err)
	}
	if err := verifier.VerifyFeed(response); err != nil {
		t.Fatalf("verification via previous key: %v", err)
	}
	if _, err := NewSigner(seedB, "new-1", map[string]ed25519.PublicKey{"new-1": signerA.PublicKey()}); err == nil {
		t.Fatal("previous keys including current key id should fail")
	}
}

func TestEphemeralSignerLogsWarning(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	signer, err := FromConfig(nil, "", nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	if !signer.IsEphemeral() {
		t.Fatal("signer should be ephemeral")
	}
	if len(signer.PublicKey()) != ed25519.PublicKeySize {
		t.Fatal("ephemeral signer missing public key")
	}
	logOutput := buf.String()
	if !strings.Contains(logOutput, "EPHEMERAL") || !strings.Contains(logOutput, signer.KeyID()) {
		t.Fatalf("ephemeral warning not prominent: %q", logOutput)
	}
	response, err := signer.SignDocument(map[string]any{"key_id": signer.KeyID()})
	if err != nil {
		t.Fatal(err)
	}
	if err := signer.VerifyFeed(response); err != nil {
		t.Fatalf("ephemeral signature verification: %v", err)
	}
}

func TestParsePreviousPublicKeys(t *testing.T) {
	seed := testSeed(t, 0x55)
	signer, err := NewSigner(seed, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(signer.PublicKey())
	parsed, err := ParsePreviousPublicKeys(`{"old-1":"` + pubB64 + `","old-2":"` + base64.RawURLEncoding.EncodeToString(signer.PublicKey()) + `"}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 2 || !bytes.Equal(parsed["old-1"], signer.PublicKey()) || !bytes.Equal(parsed["old-2"], signer.PublicKey()) {
		t.Fatalf("parsed previous keys = %v", parsed)
	}
	if nilMap, err := ParsePreviousPublicKeys("  "); err != nil || nilMap != nil {
		t.Fatalf("empty previous keys: map=%v err=%v", nilMap, err)
	}
	bad := []string{
		`[]`,
		`{"bad id!":"` + pubB64 + `"}`,
		`{"old-1":"not base64"}`,
		`{"old-1":null}`,
		`{"old-1":42}`,
		`{"old-1":"` + base64.StdEncoding.EncodeToString([]byte("short")) + `"}`,
		`{"old-1":"` + pubB64 + `","old-1":"` + pubB64 + `"}`,
	}
	for _, raw := range bad {
		if _, err := ParsePreviousPublicKeys(raw); err == nil {
			t.Errorf("ParsePreviousPublicKeys(%s) should fail", raw)
		}
	}
}

func TestCanonicalJSON(t *testing.T) {
	input := []byte(`{ "b": 1, "a": [ true, null, "x<y>&z\"\\\n\t\u0001\u2028" ], "nested": { "z": "é", "a": 2 } }`)
	got, err := CanonicalizeJSON(input)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"a":[true,null,"x<y>&z\"\\\n\t\u0001` + "\u2028" + `"],"b":1,"nested":{"a":2,"z":"é"}}`
	if string(got) != want {
		t.Fatalf("canonical JSON mismatch:\n got: %s\nwant: %s", got, want)
	}
	again, err := CanonicalizeJSON(got)
	if err != nil || !bytes.Equal(again, got) {
		t.Fatalf("canonicalization is not idempotent: %s err=%v", again, err)
	}
	for _, bad := range []string{`{"a":1} extra`, `{"a":}`, ``, `1 2`} {
		if _, err := CanonicalizeJSON([]byte(bad)); err == nil {
			t.Errorf("CanonicalizeJSON(%q) should fail", bad)
		}
	}
}

func TestSignDocumentAndVerify(t *testing.T) {
	seed := testSeed(t, 0x66)
	signer, err := NewSigner(seed, "test-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{
		"rules_revision": "7",
		"issued_at":      "2027-01-01T12:00:00Z",
		"key_id":         "test-1",
		"advisories": []any{
			map[string]any{"id": "adv_1", "title": "T <&> \"quoted\"", "references": []any{}},
		},
		"rules": []any{},
	}
	response, err := signer.SignDocument(payload)
	if err != nil {
		t.Fatal(err)
	}
	// Deterministic bytes for the same payload.
	response2, err := signer.SignDocument(payload)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(response, response2) {
		t.Fatal("SignDocument is not deterministic")
	}
	if err := signer.VerifyFeed(response); err != nil {
		t.Fatalf("VerifyFeed: %v", err)
	}

	// Manual verification with the raw Ed25519 public key and documented
	// canonicalization rules.
	obj, err := decodeJSONObject(response)
	if err != nil {
		t.Fatal(err)
	}
	sigText, ok := obj["signature"].(string)
	if !ok || sigText == "" {
		t.Fatal("response missing signature")
	}
	sig, err := base64.StdEncoding.DecodeString(sigText)
	if err != nil || len(sig) != ed25519.SignatureSize {
		t.Fatalf("signature base64 invalid: %v", err)
	}
	delete(obj, "signature")
	canonicalPayload, err := canonicalEncode(obj)
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(signer.PublicKey(), canonicalPayload, sig) {
		t.Fatal("raw Ed25519 verification failed")
	}
	// Canonical payload helper returns the same signing input.
	fromFeed, err := CanonicalPayloadFromFeed(response)
	if err != nil || !bytes.Equal(fromFeed, canonicalPayload) {
		t.Fatalf("CanonicalPayloadFromFeed mismatch: err=%v", err)
	}
	// The payload is canonical: signature removed from the canonical document
	// exactly yields the signing input, so removing "signature" textually is
	// also possible.
	if !bytes.Contains(response, []byte(`"signature":"`+sigText+`"`)) {
		t.Fatal("response is not canonical JSON containing the signature member")
	}
	// Textual removal of the signature member leaves the canonical payload.
	withoutSig := bytes.Replace(response, []byte(`,"signature":"`+sigText+`"`), nil, 1)
	if !bytes.Equal(withoutSig, canonicalPayload) {
		t.Fatalf("textual signature removal mismatch:\n%s\n%s", withoutSig, canonicalPayload)
	}

	// Tampering fails verification.
	tampered := bytes.Replace(response, []byte(`"rules_revision":"7"`), []byte(`"rules_revision":"8"`), 1)
	if err := signer.VerifyFeed(tampered); err == nil {
		t.Fatal("tampered feed should fail verification")
	}
	if err := signer.VerifyFeed([]byte(`{"key_id":"test-1","signature":"AAAA"}`)); err == nil {
		t.Fatal("invalid signature should fail verification")
	}
	if err := signer.VerifyFeed(bytes.Replace(response, []byte(`"key_id":"test-1"`), []byte(`"key_id":"other"`), 1)); err == nil {
		t.Fatal("unknown key id should fail verification")
	}
	if _, err := signer.SignDocument(map[string]any{"signature": "pre-existing"}); err == nil {
		t.Fatal("payload containing signature should be rejected")
	}
}
