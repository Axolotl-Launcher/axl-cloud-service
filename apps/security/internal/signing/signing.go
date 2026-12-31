// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package signing implements the security feed signing key management,
// canonical JSON serialization and Ed25519 sign/verify helpers.
package signing

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/jsonstrict"
)

var keyIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidateKeyID checks the key identifier syntax.
func ValidateKeyID(id string) error {
	if !keyIDPattern.MatchString(id) {
		return fmt.Errorf("key_id must match ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$")
	}
	return nil
}

// DeriveKeyID derives a key identifier from a public key as
// "key-<first 8 hex characters of SHA-256(pubkey)>".
func DeriveKeyID(pub ed25519.PublicKey) string {
	if len(pub) != ed25519.PublicKeySize {
		return ""
	}
	sum := sha256.Sum256(pub)
	return "key-" + hex.EncodeToString(sum[:4])
}

// ParseSeedString parses a 32-byte Ed25519 seed encoded as 64 hex characters
// or as base64url (with or without padding).
func ParseSeedString(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("signing key must not be empty")
	}
	if len(s) == 64 {
		if seed, err := hex.DecodeString(s); err == nil && len(seed) == ed25519.SeedSize {
			return seed, nil
		}
	}
	if strings.ContainsAny(s, "+/") {
		return nil, errors.New("signing key must be a 32-byte Ed25519 seed encoded as 64 hex characters or base64url")
	}
	var (
		seed []byte
		err  error
	)
	if strings.HasSuffix(s, "=") {
		seed, err = base64.URLEncoding.DecodeString(s)
	} else {
		seed, err = base64.RawURLEncoding.DecodeString(s)
	}
	if err == nil && len(seed) == ed25519.SeedSize {
		return seed, nil
	}
	return nil, errors.New("signing key must be a 32-byte Ed25519 seed encoded as 64 hex characters or base64url")
}

func ParsePublicKeyString(raw string) (ed25519.PublicKey, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("public key must not be empty")
	}
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		decoded, err := enc.DecodeString(s)
		if err == nil && len(decoded) == ed25519.PublicKeySize {
			pub := make(ed25519.PublicKey, ed25519.PublicKeySize)
			copy(pub, decoded)
			return pub, nil
		}
	}
	return nil, errors.New("public key must be a base64-encoded 32-byte Ed25519 public key")
}

// ParsePreviousPublicKeys parses the SECURITY_PREVIOUS_PUBLIC_KEYS JSON
// object of the form {"<key_id>": "<base64 public key>"}.
func ParsePreviousPublicKeys(raw string) (map[string]ed25519.PublicKey, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	obj, err := jsonstrict.DecodeObject([]byte(raw))
	if err != nil {
		return nil, fmt.Errorf("must be a JSON object mapping key ids to base64 public keys: %v", err)
	}
	out := make(map[string]ed25519.PublicKey, len(obj))
	for keyID, value := range obj {
		if err := ValidateKeyID(keyID); err != nil {
			return nil, fmt.Errorf("invalid key id %q: %v", keyID, err)
		}
		if jsonstrict.IsNull(value) {
			return nil, fmt.Errorf("public key for %q must be a base64 string", keyID)
		}
		encoded, err := jsonstrict.DecodeString(value)
		if err != nil {
			return nil, fmt.Errorf("public key for %q must be a base64 string", keyID)
		}
		pub, err := ParsePublicKeyString(encoded)
		if err != nil {
			return nil, fmt.Errorf("invalid public key for %q: %v", keyID, err)
		}
		out[keyID] = pub
	}
	return out, nil
}

// Signer holds the current Ed25519 signing key and optional previous public
// keys used to verify feeds signed before a key rotation.
type Signer struct {
	keyID     string
	private   ed25519.PrivateKey
	public    ed25519.PublicKey
	previous  map[string]ed25519.PublicKey
	ephemeral bool
}

// NewSigner builds a Signer from a 32-byte seed. When seed is nil an ephemeral
// key is generated with crypto/rand. When keyID is empty it is derived from
// the public key. previous maps key ids to public keys accepted for
// verification in addition to the current key.
func NewSigner(seed []byte, keyID string, previous map[string]ed25519.PublicKey) (*Signer, error) {
	var (
		pub       ed25519.PublicKey
		priv      ed25519.PrivateKey
		ephemeral bool
	)
	if seed == nil {
		generatedPub, generatedPriv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("generate ephemeral Ed25519 key: %w", err)
		}
		pub, priv = generatedPub, generatedPriv
		ephemeral = true
	} else {
		if len(seed) != ed25519.SeedSize {
			return nil, fmt.Errorf("signing key seed must be %d bytes", ed25519.SeedSize)
		}
		priv = ed25519.NewKeyFromSeed(seed)
		pub = priv.Public().(ed25519.PublicKey)
	}
	resolvedKeyID := strings.TrimSpace(keyID)
	if resolvedKeyID == "" {
		resolvedKeyID = DeriveKeyID(pub)
	}
	if err := ValidateKeyID(resolvedKeyID); err != nil {
		return nil, err
	}
	prevCopy := make(map[string]ed25519.PublicKey, len(previous))
	for id, prevPub := range previous {
		if err := ValidateKeyID(id); err != nil {
			return nil, fmt.Errorf("previous public key %q: %v", id, err)
		}
		if len(prevPub) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("previous public key %q must be %d bytes", id, ed25519.PublicKeySize)
		}
		if id == resolvedKeyID {
			return nil, fmt.Errorf("previous public keys must not include the current key_id %q", id)
		}
		copied := make(ed25519.PublicKey, len(prevPub))
		copy(copied, prevPub)
		prevCopy[id] = copied
	}
	privateCopy := make(ed25519.PrivateKey, len(priv))
	copy(privateCopy, priv)
	publicCopy := make(ed25519.PublicKey, len(pub))
	copy(publicCopy, pub)
	return &Signer{
		keyID:     resolvedKeyID,
		private:   privateCopy,
		public:    publicCopy,
		previous:  prevCopy,
		ephemeral: ephemeral,
	}, nil
}

// FromConfig builds a Signer and logs a prominent warning when no seed was
// configured and an ephemeral key had to be generated.
func FromConfig(seed []byte, keyID string, previous map[string]ed25519.PublicKey, logger *slog.Logger) (*Signer, error) {
	signer, err := NewSigner(seed, keyID, previous)
	if err != nil {
		return nil, err
	}
	if signer.ephemeral && logger != nil {
		logger.Warn("SECURITY_SIGNING_KEY is not configured; generated an EPHEMERAL Ed25519 signing key for this process. The key changes on every restart. NEVER use an ephemeral key in production.",
			"key_id", signer.keyID,
			"public_key", base64.StdEncoding.EncodeToString(signer.public),
		)
	}
	return signer, nil
}

// KeyID returns the current key identifier.
func (s *Signer) KeyID() string {
	if s == nil {
		return ""
	}
	return s.keyID
}

// PublicKey returns a copy of the current Ed25519 public key.
func (s *Signer) PublicKey() ed25519.PublicKey {
	if s == nil {
		return nil
	}
	out := make(ed25519.PublicKey, len(s.public))
	copy(out, s.public)
	return out
}

// PreviousPublicKeys returns a copy of the previous public key map.
func (s *Signer) PreviousPublicKeys() map[string]ed25519.PublicKey {
	if s == nil {
		return nil
	}
	out := make(map[string]ed25519.PublicKey, len(s.previous))
	for id, pub := range s.previous {
		copied := make(ed25519.PublicKey, len(pub))
		copy(copied, pub)
		out[id] = copied
	}
	return out
}

// IsEphemeral reports whether the signer uses an ephemeral generated key.
func (s *Signer) IsEphemeral() bool {
	return s != nil && s.ephemeral
}

// CanonicalizePayload encodes a payload value as canonical JSON after
// normalizing it through encoding/json. The payload must be a JSON object and
// must not already contain a "signature" member.
func CanonicalizePayload(payload any) ([]byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal feed payload: %w", err)
	}
	obj, err := decodeJSONObject(raw)
	if err != nil {
		return nil, fmt.Errorf("decode feed payload: %w", err)
	}
	if _, exists := obj["signature"]; exists {
		return nil, errors.New("feed payload must not contain a signature field")
	}
	return canonicalEncode(obj)
}

// SignCanonical returns the standard base64-encoded Ed25519 signature over
// canonical payload bytes.
func (s *Signer) SignCanonical(canonical []byte) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(s.private, canonical))
}

// SignDocument canonicalizes payload, signs the canonical payload and returns
// the canonical JSON response document with the "signature" member added.
// The same payload always yields the same bytes.
func (s *Signer) SignDocument(payload any) ([]byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal feed payload: %w", err)
	}
	obj, err := decodeJSONObject(raw)
	if err != nil {
		return nil, fmt.Errorf("decode feed payload: %w", err)
	}
	if _, exists := obj["signature"]; exists {
		return nil, errors.New("feed payload must not contain a signature field")
	}
	canonicalPayload, err := canonicalEncode(obj)
	if err != nil {
		return nil, err
	}
	obj["signature"] = s.SignCanonical(canonicalPayload)
	return canonicalEncode(obj)
}

// VerifyFeed verifies a signed feed response with the current or any previous
// public key of this signer.
func (s *Signer) VerifyFeed(response []byte) error {
	if s == nil {
		return errors.New("signer is nil")
	}
	return VerifyFeed(response, func(keyID string) (ed25519.PublicKey, bool) {
		if keyID == s.keyID {
			return s.public, true
		}
		pub, ok := s.previous[keyID]
		return pub, ok
	})
}

// VerifyFeed verifies a signed feed response: it extracts key_id and
// signature, removes signature from the document, canonicalizes the remaining
// payload and checks the Ed25519 signature with the public key returned by
// lookup for key_id.
func VerifyFeed(response []byte, lookup func(keyID string) (ed25519.PublicKey, bool)) error {
	obj, err := decodeJSONObject(response)
	if err != nil {
		return fmt.Errorf("decode signed feed: %w", err)
	}
	keyID, _ := obj["key_id"].(string)
	if keyID == "" {
		return errors.New("signed feed is missing key_id")
	}
	signatureText, _ := obj["signature"].(string)
	if signatureText == "" {
		return errors.New("signed feed is missing signature")
	}
	signature, err := base64.StdEncoding.DecodeString(signatureText)
	if err != nil || len(signature) != ed25519.SignatureSize {
		return errors.New("signed feed signature is not valid base64-encoded Ed25519 data")
	}
	if lookup == nil {
		return errors.New("no public key lookup provided")
	}
	pub, ok := lookup(keyID)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("unknown signing key %q", keyID)
	}
	delete(obj, "signature")
	canonicalPayload, err := canonicalEncode(obj)
	if err != nil {
		return fmt.Errorf("canonicalize signed feed: %w", err)
	}
	if !ed25519.Verify(pub, canonicalPayload, signature) {
		return errors.New("feed signature verification failed")
	}
	return nil
}

// CanonicalPayloadFromFeed returns the canonical signing input (the canonical
// feed document with "signature" removed) for a signed feed response.
func CanonicalPayloadFromFeed(response []byte) ([]byte, error) {
	obj, err := decodeJSONObject(bytes.TrimSpace(response))
	if err != nil {
		return nil, err
	}
	if _, ok := obj["signature"]; !ok {
		return nil, errors.New("feed has no signature member")
	}
	delete(obj, "signature")
	return canonicalEncode(obj)
}
