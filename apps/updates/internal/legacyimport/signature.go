// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package legacyimport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const maxLegacySignatureBytes = 65536

// populateSignatures fetches detached legacy .sig files and stores their
// content on the owning public artifacts, matching the new release ingest
// behavior (signature content in Artifact.Signature, filename in
// Artifact.SignatureFilename). Inline signatures are kept as-is.
func populateSignatures(ctx context.Context, client *http.Client, mapped *mappedVersion, timeout time.Duration) error {
	if mapped == nil || len(mapped.SignatureFiles) == 0 {
		return nil
	}
	for i := range mapped.Artifacts {
		a := &mapped.Artifacts[i]
		if !a.IsPublic {
			continue
		}
		if a.Signature != nil && strings.TrimSpace(*a.Signature) != "" {
			continue
		}
		if a.SignatureFilename == nil || strings.TrimSpace(*a.SignatureFilename) == "" {
			continue
		}
		ref, ok := mapped.SignatureFiles[a.Filename]
		if !ok {
			continue
		}
		content, err := fetchLegacySignature(ctx, client, ref, timeout)
		if err != nil {
			return fmt.Errorf("signature %q for %q: %w", ref.Filename, a.Filename, err)
		}
		a.Signature = &content
	}
	return nil
}

func fetchLegacySignature(ctx context.Context, client *http.Client, ref legacySignatureFile, timeout time.Duration) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, ref.SourceURL, nil)
	if err != nil {
		return "", fmt.Errorf("build request for %s: %w", ref.SourceURL, err)
	}
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("GET %s: %w", ref.SourceURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s returned HTTP %d", ref.SourceURL, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxLegacySignatureBytes+1))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", ref.SourceURL, err)
	}
	if len(body) > maxLegacySignatureBytes {
		return "", fmt.Errorf("signature %q exceeds %d bytes", ref.Filename, maxLegacySignatureBytes)
	}
	if ref.SizeBytes != nil && int64(len(body)) != *ref.SizeBytes {
		return "", fmt.Errorf("signature %q size mismatch: got %d bytes, want %d", ref.Filename, len(body), *ref.SizeBytes)
	}
	if ref.SHA256 != "" {
		sum := sha256.Sum256(body)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), ref.SHA256) {
			return "", fmt.Errorf("signature %q sha256 mismatch", ref.Filename)
		}
	}
	if !utf8.Valid(body) || strings.TrimSpace(string(body)) == "" {
		return "", fmt.Errorf("signature %q is empty or not valid UTF-8", ref.Filename)
	}
	return string(body), nil
}
