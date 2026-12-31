// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/catalog"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
)

// mirrorDesiredArtifact is the contract schema for one desired mirror artifact.
type mirrorDesiredArtifact struct {
	ArtifactID string `json:"artifact_id"`
	Version    string `json:"version"`
	Filename   string `json:"filename"`
	SizeBytes  int64  `json:"size_bytes"`
	SHA256     string `json:"sha256"`
	URL        string `json:"url"`
}

// mirrorManifest is the signed manifest document returned by
// GET /v1/mirror-agent/manifest.
type mirrorManifest struct {
	Revision         string                  `json:"revision"`
	IssuedAt         time.Time               `json:"issued_at"`
	KeyID            string                  `json:"key_id"`
	Signature        string                  `json:"signature"`
	DesiredArtifacts []mirrorDesiredArtifact `json:"desired_artifacts"`
	PurgeArtifactIDs []string                `json:"purge_artifact_ids"`
}

// signableManifest is the canonical document covered by the Ed25519
// signature: the manifest with `signature` removed.
type signableManifest struct {
	Revision         string                  `json:"revision"`
	IssuedAt         time.Time               `json:"issued_at"`
	KeyID            string                  `json:"key_id"`
	DesiredArtifacts []mirrorDesiredArtifact `json:"desired_artifacts"`
	PurgeArtifactIDs []string                `json:"purge_artifact_ids"`
}

// manifestRevisionState is the hashed subset that defines a manifest revision.
type manifestRevisionState struct {
	DesiredArtifacts []mirrorDesiredArtifact `json:"desired_artifacts"`
	PurgeArtifactIDs []string                `json:"purge_artifact_ids"`
}

// canonicalJSON serializes v as compact UTF-8 JSON with HTML escaping disabled
// and no trailing newline. It defines the canonical form signed by the
// manifest Ed25519 signature.
func canonicalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// buildDesiredArtifacts derives the desired mirror artifacts from a catalog
// snapshot. desiredIDs contains every ready, non-revoked artifact id (even
// those lacking a download URL, which are excluded from the contract list).
func buildDesiredArtifacts(artifacts []catalog.Artifact) ([]mirrorDesiredArtifact, map[string]bool) {
	desiredIDs := map[string]bool{}
	byID := map[string]mirrorDesiredArtifact{}
	for _, a := range artifacts {
		if a.ID == "" || a.Revoked || !a.Ready {
			continue
		}
		desiredIDs[a.ID] = true
		rawURL := strings.TrimSpace(a.URLOrigin)
		if rawURL == "" && a.URLGitHub != nil {
			rawURL = strings.TrimSpace(*a.URLGitHub)
		}
		if rawURL == "" {
			continue
		}
		if _, exists := byID[a.ID]; exists {
			continue
		}
		byID[a.ID] = mirrorDesiredArtifact{
			ArtifactID: a.ID,
			Version:    a.Version,
			Filename:   a.Filename,
			SizeBytes:  a.SizeBytes,
			SHA256:     a.SHA256,
			URL:        rawURL,
		}
	}
	desired := make([]mirrorDesiredArtifact, 0, len(byID))
	for _, item := range byID {
		desired = append(desired, item)
	}
	sort.Slice(desired, func(i, j int) bool { return desired[i].ArtifactID < desired[j].ArtifactID })
	return desired, desiredIDs
}

// purgeCandidates selects rows that must be purged (not desired anymore and
// not confirmed purged yet) and the subset whose purge_requested_at must be
// stamped now.
func purgeCandidates(rows []domain.MirrorArtifact, desiredIDs map[string]bool) (purgeIDs []string, toMark []string) {
	purgeIDs = []string{}
	toMark = []string{}
	for _, row := range rows {
		if row.PurgedAt != nil {
			continue
		}
		if desiredIDs[row.ArtifactID] {
			continue
		}
		switch row.State {
		case domain.StateAvailable, domain.StatePending, domain.StateFailed:
		default:
			continue
		}
		purgeIDs = append(purgeIDs, row.ArtifactID)
		if row.PurgeRequestedAt == nil {
			toMark = append(toMark, row.ArtifactID)
		}
	}
	sort.Strings(purgeIDs)
	sort.Strings(toMark)
	return purgeIDs, toMark
}

func manifestRevision(desired []mirrorDesiredArtifact, purgeIDs []string) (string, error) {
	if desired == nil {
		desired = []mirrorDesiredArtifact{}
	}
	if purgeIDs == nil {
		purgeIDs = []string{}
	}
	canonical, err := canonicalJSON(manifestRevisionState{DesiredArtifacts: desired, PurgeArtifactIDs: purgeIDs})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return "mrev_" + hex.EncodeToString(sum[:16]), nil
}

func signMirrorManifest(key ed25519.PrivateKey, keyID string, issuedAt time.Time, desired []mirrorDesiredArtifact, purgeIDs []string) (mirrorManifest, error) {
	if len(key) != ed25519.PrivateKeySize {
		return mirrorManifest{}, errors.New("manifest signing key is not configured")
	}
	if desired == nil {
		desired = []mirrorDesiredArtifact{}
	}
	if purgeIDs == nil {
		purgeIDs = []string{}
	}
	revision, err := manifestRevision(desired, purgeIDs)
	if err != nil {
		return mirrorManifest{}, err
	}
	signable := signableManifest{
		Revision:         revision,
		IssuedAt:         issuedAt.UTC(),
		KeyID:            keyID,
		DesiredArtifacts: desired,
		PurgeArtifactIDs: purgeIDs,
	}
	canonical, err := canonicalJSON(signable)
	if err != nil {
		return mirrorManifest{}, err
	}
	sig := ed25519.Sign(key, canonical)
	return mirrorManifest{
		Revision:         revision,
		IssuedAt:         issuedAt.UTC(),
		KeyID:            keyID,
		Signature:        base64.StdEncoding.EncodeToString(sig),
		DesiredArtifacts: desired,
		PurgeArtifactIDs: purgeIDs,
	}, nil
}
