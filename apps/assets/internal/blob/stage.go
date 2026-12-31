// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package blob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/store"
)

const maxArtifactsPerStage = 100

// StageRequest is the body of POST /internal/releases/{version}/stage.
type StageRequest struct {
	ReleaseTag *string           `json:"release_tag,omitempty"`
	ReleaseID  *int64            `json:"release_id,omitempty"`
	Channels   []string          `json:"channels,omitempty"`
	Artifacts  []ArtifactRequest `json:"artifacts"`
}

// ArtifactRequest describes one artifact to stage. A normal artifact carries a
// download URL and may attach a companion signature via Signature. A standalone
// signature file may instead set IsSignature=true, SignatureOf=<base filename>
// and supply either URL or inline Content.
type ArtifactRequest struct {
	Filename    string            `json:"filename"`
	URL         string            `json:"url,omitempty"`
	SizeBytes   *int64            `json:"size_bytes,omitempty"`
	SHA256      string            `json:"sha256,omitempty"`
	Signature   *SignatureRequest `json:"signature,omitempty"`
	IsSignature bool              `json:"is_signature,omitempty"`
	SignatureOf string            `json:"signature_of,omitempty"`
	Content     *string           `json:"content,omitempty"`
}

// SignatureRequest describes an inline or downloadable companion signature.
type SignatureRequest struct {
	Filename  string  `json:"filename"`
	Content   *string `json:"content,omitempty"`
	URL       string  `json:"url,omitempty"`
	SizeBytes *int64  `json:"size_bytes,omitempty"`
	SHA256    string  `json:"sha256,omitempty"`
}

// UnmarshalJSON accepts the canonical nested signature object as well as the
// legacy shorthand where `signature` is inline text accompanied by an optional
// `signature_filename` (defaulting to "<filename>.sig").
func (a *ArtifactRequest) UnmarshalJSON(data []byte) error {
	type rawArtifact struct {
		Filename          string          `json:"filename"`
		URL               string          `json:"url"`
		SizeBytes         *int64          `json:"size_bytes"`
		SHA256            string          `json:"sha256"`
		Signature         json.RawMessage `json:"signature"`
		SignatureFilename string          `json:"signature_filename"`
		IsSignature       bool            `json:"is_signature"`
		SignatureOf       string          `json:"signature_of"`
		Content           *string         `json:"content"`
	}
	var raw rawArtifact
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	out := ArtifactRequest{
		Filename:    raw.Filename,
		URL:         raw.URL,
		SizeBytes:   raw.SizeBytes,
		SHA256:      raw.SHA256,
		IsSignature: raw.IsSignature,
		SignatureOf: raw.SignatureOf,
		Content:     raw.Content,
	}
	sig := strings.TrimSpace(string(raw.Signature))
	switch {
	case sig == "" || sig == "null":
		if raw.SignatureFilename != "" {
			// A signature filename without content or URL is incomplete.
			out.Signature = &SignatureRequest{Filename: raw.SignatureFilename}
		}
	case strings.HasPrefix(sig, "{"):
		var nested SignatureRequest
		if err := json.Unmarshal(raw.Signature, &nested); err != nil {
			return fmt.Errorf("signature: %w", err)
		}
		out.Signature = &nested
	case strings.HasPrefix(sig, `"`):
		var text string
		if err := json.Unmarshal(raw.Signature, &text); err != nil {
			return fmt.Errorf("signature: %w", err)
		}
		if text != "" || raw.SignatureFilename != "" {
			name := raw.SignatureFilename
			if name == "" {
				name = raw.Filename + ".sig"
			}
			out.Signature = &SignatureRequest{Filename: name, Content: &text}
		}
	default:
		return fmt.Errorf("signature must be an object or a string")
	}
	*a = out
	return nil
}

// StoredBlob is one entry of the stage response.
type StoredBlob struct {
	Filename     string  `json:"filename"`
	SizeBytes    int64   `json:"size_bytes"`
	SHA256       string  `json:"sha256"`
	RelativePath string  `json:"relative_path"`
	ContentType  string  `json:"content_type"`
	IsSignature  bool    `json:"is_signature"`
	SignatureOf  *string `json:"signature_of,omitempty"`
}

// StageResult is the response body of POST /internal/releases/{version}/stage.
type StageResult struct {
	Version string       `json:"version"`
	Stored  []StoredBlob `json:"stored"`
}

type stageSpec struct {
	filename    string
	url         string
	content     *string
	sizeBytes   *int64
	sha256      string
	isSignature bool
	signatureOf *string
	contentType string

	existing      *store.Blob
	reuseExisting *store.Blob
}

type stagedBlob struct {
	filename     string
	sizeBytes    int64
	sha256       string
	relativePath string
	contentType  string
	isSignature  bool
	signatureOf  *string
}

// Stage validates and downloads the requested artifacts into DIST_ROOT,
// enforcing size and checksum metadata and rolling back every file this
// request created if any step fails.
func (s *Service) Stage(ctx context.Context, version string, req StageRequest) (StageResult, error) {
	if !ValidVersion(version) {
		return StageResult{}, errInvalid("invalid version")
	}
	if len(req.Artifacts) == 0 {
		return StageResult{}, errInvalid("artifacts must not be empty")
	}
	if len(req.Artifacts) > maxArtifactsPerStage {
		return StageResult{}, errInvalid(fmt.Sprintf("artifacts must contain at most %d entries", maxArtifactsPerStage))
	}
	channels, err := normalizeChannels(req.Channels)
	if err != nil {
		return StageResult{}, err
	}
	var releaseTag *string
	if req.ReleaseTag != nil {
		tag := strings.TrimSpace(*req.ReleaseTag)
		if tag != "" {
			if len(tag) > 255 || hasControlChars(tag) {
				return StageResult{}, errInvalid("release_tag is invalid")
			}
			releaseTag = &tag
		}
	}
	if req.ReleaseID != nil && *req.ReleaseID < 0 {
		return StageResult{}, errInvalid("release_id must not be negative")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	specs, err := s.buildStageSpecs(ctx, version, req.Artifacts)
	if err != nil {
		return StageResult{}, err
	}

	existingRows, err := s.store.ListBlobsByVersion(ctx, version)
	if err != nil {
		return StageResult{}, fmt.Errorf("load version manifest: %w", err)
	}
	existingByFilename := make(map[string]store.Blob, len(existingRows))
	for _, row := range existingRows {
		existingByFilename[row.Filename] = row
	}
	if err := s.precheckStageSpecs(version, specs, existingByFilename); err != nil {
		return StageResult{}, err
	}

	opCtx, cancel := context.WithTimeout(ctx, s.opts.DownloadTimeout)
	defer cancel()

	versionDir := filepath.Join(s.opts.DistRoot, version)
	versionDirExisted := dirExists(versionDir)
	var createdFiles []string
	var temps []string
	success := false
	defer func() {
		for _, tmp := range temps {
			_ = os.Remove(tmp)
		}
		if !success {
			for _, created := range createdFiles {
				_ = os.Remove(created)
			}
			if !versionDirExisted {
				_ = os.Remove(versionDir)
			}
		}
	}()

	staged := make([]stagedBlob, 0, len(specs))
	for _, sp := range specs {
		if err := opCtx.Err(); err != nil {
			return StageResult{}, errDownloadFailed("staging timed out")
		}
		var sizeBytes int64
		var sum string
		relativePath := path.Join(version, sp.filename)

		if sp.reuseExisting != nil {
			sizeBytes = sp.reuseExisting.SizeBytes
			sum = sp.reuseExisting.SHA256
		} else {
			tmpPath, actualSize, actualSHA, err := s.acquireTemp(opCtx, sp)
			if err != nil {
				return StageResult{}, err
			}
			temps = append(temps, tmpPath)
			sizeBytes = actualSize
			sum = actualSHA

			destPath, err := s.BlobPath(version, sp.filename)
			if err != nil {
				return StageResult{}, err
			}
			if err := os.MkdirAll(versionDir, 0o755); err != nil {
				return StageResult{}, fmt.Errorf("create version directory: %w", err)
			}
			info, statErr := os.Lstat(destPath)
			switch {
			case statErr == nil:
				if !info.Mode().IsRegular() {
					return StageResult{}, errConflict(fmt.Sprintf("destination %s exists and is not a regular file", sp.filename))
				}
				existingSHA, err := hashFile(destPath)
				if err != nil {
					return StageResult{}, fmt.Errorf("hash existing file %s: %w", sp.filename, err)
				}
				if !strings.EqualFold(existingSHA, sum) {
					return StageResult{}, errConflict(fmt.Sprintf("destination %s already exists with different content", sp.filename))
				}
				// Identical pre-existing file: keep it, discard the staged copy.
				_ = os.Remove(tmpPath)
			case errors.Is(statErr, os.ErrNotExist):
				if err := os.Rename(tmpPath, destPath); err != nil {
					return StageResult{}, fmt.Errorf("install blob %s: %w", sp.filename, err)
				}
				createdFiles = append(createdFiles, destPath)
			default:
				return StageResult{}, fmt.Errorf("stat destination %s: %w", sp.filename, statErr)
			}
		}

		var sigOf *string
		if sp.signatureOf != nil {
			v := *sp.signatureOf
			sigOf = &v
		}
		staged = append(staged, stagedBlob{
			filename:     sp.filename,
			sizeBytes:    sizeBytes,
			sha256:       sum,
			relativePath: relativePath,
			contentType:  sp.contentType,
			isSignature:  sp.isSignature,
			signatureOf:  sigOf,
		})
	}

	blobsIn := make([]store.StageBlob, 0, len(staged))
	for _, b := range staged {
		blobsIn = append(blobsIn, store.StageBlob{
			Filename:     b.filename,
			SizeBytes:    b.sizeBytes,
			SHA256:       b.sha256,
			RelativePath: b.relativePath,
			ContentType:  b.contentType,
			SignatureOf:  b.signatureOf,
			IsSignature:  b.isSignature,
		})
	}
	now := s.opts.Now().UTC()
	rows, err := s.store.StageBlobs(ctx, store.StageInput{
		Version:    version,
		ReleaseTag: releaseTag,
		ReleaseID:  req.ReleaseID,
		Channels:   channels,
		Blobs:      blobsIn,
	}, now)
	if err != nil {
		return StageResult{}, fmt.Errorf("persist stage manifest: %w", err)
	}
	success = true

	result := StageResult{Version: version, Stored: make([]StoredBlob, 0, len(rows))}
	for _, row := range rows {
		result.Stored = append(result.Stored, StoredBlob{
			Filename:     row.Filename,
			SizeBytes:    row.SizeBytes,
			SHA256:       row.SHA256,
			RelativePath: row.RelativePath,
			ContentType:  row.ContentType,
			IsSignature:  row.IsSignature,
			SignatureOf:  row.SignatureOf,
		})
	}
	return result, nil
}

func normalizeChannels(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, entry := range raw {
		ch := strings.TrimSpace(entry)
		if ch == "" || len(ch) > 64 || hasControlChars(ch) {
			return nil, errInvalid("channels contains an invalid channel")
		}
		if _, ok := seen[ch]; ok {
			continue
		}
		seen[ch] = struct{}{}
		out = append(out, ch)
	}
	return out, nil
}

func (s *Service) buildStageSpecs(ctx context.Context, version string, artifacts []ArtifactRequest) ([]*stageSpec, error) {
	specs := make([]*stageSpec, 0, len(artifacts))
	seen := make(map[string]struct{}, len(artifacts)*2)
	mainNames := make(map[string]struct{}, len(artifacts))
	type pendingBase struct {
		sigFilename string
		base        string
	}
	var pending []pendingBase

	addSpec := func(sp *stageSpec) error {
		if !ValidFilename(sp.filename) {
			return errInvalid(fmt.Sprintf("invalid filename %q", sp.filename))
		}
		if _, dup := seen[sp.filename]; dup {
			return errInvalid(fmt.Sprintf("duplicate filename %q", sp.filename))
		}
		seen[sp.filename] = struct{}{}
		specs = append(specs, sp)
		return nil
	}

	validateSize := func(size *int64, what string) error {
		if size == nil {
			return nil
		}
		if *size < 0 {
			return errInvalid(fmt.Sprintf("%s size_bytes must not be negative", what))
		}
		if *size > s.opts.MaxArtifactBytes {
			return errTooLarge(fmt.Sprintf("%s exceeds maximum artifact size of %d bytes", what, s.opts.MaxArtifactBytes))
		}
		return nil
	}

	for _, a := range artifacts {
		if a.IsSignature {
			if a.Signature != nil {
				return nil, errInvalid("a standalone signature artifact cannot carry a nested signature")
			}
			if a.Content != nil && a.URL != "" {
				return nil, errInvalid("a signature artifact must provide either url or content, not both")
			}
			if a.Content == nil && a.URL == "" {
				return nil, errInvalid("a signature artifact requires url or content")
			}
			if a.URL != "" {
				if err := validateHTTPURL(a.URL); err != nil {
					return nil, err
				}
			}
			if err := validateSize(a.SizeBytes, a.Filename); err != nil {
				return nil, err
			}
			sum, err := normalizeSHA256(a.SHA256)
			if err != nil {
				return nil, err
			}
			if !ValidFilename(a.SignatureOf) {
				return nil, errInvalid("signature_of must name a valid base artifact")
			}
			if a.SignatureOf == a.Filename {
				return nil, errInvalid("a signature cannot reference itself")
			}
			base := a.SignatureOf
			sp := &stageSpec{
				filename:    a.Filename,
				url:         a.URL,
				content:     a.Content,
				sizeBytes:   a.SizeBytes,
				sha256:      sum,
				isSignature: true,
				signatureOf: &base,
				contentType: "application/octet-stream",
			}
			if err := addSpec(sp); err != nil {
				return nil, err
			}
			pending = append(pending, pendingBase{sigFilename: a.Filename, base: base})
			continue
		}

		if a.Content != nil {
			return nil, errInvalid("content is only supported on standalone signature artifacts")
		}
		if err := validateHTTPURL(a.URL); err != nil {
			return nil, err
		}
		if err := validateSize(a.SizeBytes, a.Filename); err != nil {
			return nil, err
		}
		sum, err := normalizeSHA256(a.SHA256)
		if err != nil {
			return nil, err
		}
		if err := addSpec(&stageSpec{
			filename:    a.Filename,
			url:         a.URL,
			sizeBytes:   a.SizeBytes,
			sha256:      sum,
			contentType: ContentTypeFor(a.Filename),
		}); err != nil {
			return nil, err
		}
		mainNames[a.Filename] = struct{}{}

		if a.Signature == nil {
			continue
		}
		sig := a.Signature
		if sig.Content != nil && sig.URL != "" {
			return nil, errInvalid("signature must provide either content or url, not both")
		}
		if sig.Content == nil && sig.URL == "" {
			// Neither content nor URL: skip signature entirely.
			continue
		}
		if !ValidFilename(sig.Filename) {
			return nil, errInvalid(fmt.Sprintf("invalid signature filename %q", sig.Filename))
		}
		if sig.Filename == a.Filename {
			return nil, errInvalid("signature filename must differ from its artifact filename")
		}
		if sig.URL != "" {
			if err := validateHTTPURL(sig.URL); err != nil {
				return nil, err
			}
			if err := validateSize(sig.SizeBytes, sig.Filename); err != nil {
				return nil, err
			}
		}
		sigSum, err := normalizeSHA256(sig.SHA256)
		if err != nil {
			return nil, err
		}
		base := a.Filename
		sp := &stageSpec{
			filename:    sig.Filename,
			url:         sig.URL,
			content:     sig.Content,
			sizeBytes:   sig.SizeBytes,
			sha256:      sigSum,
			isSignature: true,
			signatureOf: &base,
			contentType: "application/octet-stream",
		}
		if err := addSpec(sp); err != nil {
			return nil, err
		}
	}

	for _, p := range pending {
		if _, ok := mainNames[p.base]; ok {
			continue
		}
		existing, err := s.store.GetBlob(ctx, version, p.base)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, errInvalid(fmt.Sprintf("signature_of references unknown artifact %q", p.base))
			}
			return nil, fmt.Errorf("load signature base %s: %w", p.base, err)
		}
		if existing.IsSignature {
			return nil, errInvalid(fmt.Sprintf("signature_of %q references another signature", p.base))
		}
	}
	return specs, nil
}

func (s *Service) precheckStageSpecs(version string, specs []*stageSpec, existing map[string]store.Blob) error {
	for _, sp := range specs {
		ex, ok := existing[sp.filename]
		if !ok {
			continue
		}
		exCopy := ex
		sp.existing = &exCopy
		if sp.sha256 != "" && ex.SHA256 != "" && !strings.EqualFold(sp.sha256, ex.SHA256) {
			return errConflict(fmt.Sprintf("existing artifact %s has a different sha256", sp.filename))
		}
		if ex.State != store.StateStored {
			continue
		}
		destPath, err := s.BlobPath(version, sp.filename)
		if err != nil {
			return err
		}
		info, statErr := os.Lstat(destPath)
		if statErr != nil || !info.Mode().IsRegular() || info.Size() != ex.SizeBytes {
			continue
		}
		if sp.sizeBytes != nil && *sp.sizeBytes != ex.SizeBytes {
			return errConflict(fmt.Sprintf("existing artifact %s has a different size", sp.filename))
		}
		if sp.sha256 != "" && !strings.EqualFold(sp.sha256, ex.SHA256) {
			return errConflict(fmt.Sprintf("existing artifact %s has a different sha256", sp.filename))
		}
		reuse := exCopy
		sp.reuseExisting = &reuse
	}
	return nil
}

// acquireTemp obtains the artifact bytes into a fresh staging file, verifies
// size and checksum metadata, and returns the temp path, actual size and
// lowercase hex SHA-256.
func (s *Service) acquireTemp(ctx context.Context, sp *stageSpec) (string, int64, string, error) {
	if sp.content != nil {
		data := []byte(*sp.content)
		size := int64(len(data))
		if size > s.opts.MaxArtifactBytes {
			return "", 0, "", errTooLarge(fmt.Sprintf("%s exceeds maximum artifact size of %d bytes", sp.filename, s.opts.MaxArtifactBytes))
		}
		if sp.sizeBytes != nil && *sp.sizeBytes != size {
			return "", 0, "", errSizeMismatch(fmt.Sprintf("%s size is %d bytes, expected %d", sp.filename, size, *sp.sizeBytes))
		}
		sumArr := sha256.Sum256(data)
		sum := hex.EncodeToString(sumArr[:])
		if sp.sha256 != "" && !strings.EqualFold(sp.sha256, sum) {
			return "", 0, "", errChecksumMismatch(fmt.Sprintf("%s checksum does not match expected sha256", sp.filename))
		}
		f, err := os.CreateTemp(s.staging, "stage-*")
		if err != nil {
			return "", 0, "", fmt.Errorf("create staging file: %w", err)
		}
		tmpPath := f.Name()
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return "", 0, "", fmt.Errorf("write staging file: %w", err)
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return "", 0, "", fmt.Errorf("close staging file: %w", err)
		}
		return tmpPath, size, sum, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sp.url, nil)
	if err != nil {
		return "", 0, "", errInvalid("invalid artifact url")
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "axl-assets/1.0")
	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", 0, "", errDownloadFailed(fmt.Sprintf("download of %s timed out", sp.filename))
		}
		return "", 0, "", errDownloadFailed(fmt.Sprintf("failed to download %s", sp.filename))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return "", 0, "", errDownloadFailed(fmt.Sprintf("download of %s returned status %d", sp.filename, resp.StatusCode))
	}

	limit := s.opts.MaxArtifactBytes
	if sp.sizeBytes != nil {
		if *sp.sizeBytes > s.opts.MaxArtifactBytes {
			return "", 0, "", errTooLarge(fmt.Sprintf("%s exceeds maximum artifact size of %d bytes", sp.filename, s.opts.MaxArtifactBytes))
		}
		limit = *sp.sizeBytes
	}
	readLimit := limit
	if readLimit < math.MaxInt64 {
		readLimit++
	}

	f, err := os.CreateTemp(s.staging, "stage-*")
	if err != nil {
		return "", 0, "", fmt.Errorf("create staging file: %w", err)
	}
	tmpPath := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}

	hasher := sha256.New()
	var written int64
	buf := make([]byte, 32*1024)
	reader := io.LimitReader(resp.Body, readLimit)
	for {
		n, rerr := reader.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				cleanup()
				return "", 0, "", fmt.Errorf("write staging file: %w", werr)
			}
			_, _ = hasher.Write(buf[:n])
			written += int64(n)
			if written > limit {
				cleanup()
				if sp.sizeBytes != nil {
					return "", 0, "", errSizeMismatch(fmt.Sprintf("%s exceeds expected size of %d bytes", sp.filename, *sp.sizeBytes))
				}
				return "", 0, "", errTooLarge(fmt.Sprintf("%s exceeds maximum artifact size of %d bytes", sp.filename, s.opts.MaxArtifactBytes))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			cleanup()
			if ctx.Err() != nil {
				return "", 0, "", errDownloadFailed(fmt.Sprintf("download of %s timed out", sp.filename))
			}
			return "", 0, "", errDownloadFailed(fmt.Sprintf("failed to read download of %s", sp.filename))
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, "", fmt.Errorf("close staging file: %w", err)
	}
	if sp.sizeBytes != nil && written != *sp.sizeBytes {
		_ = os.Remove(tmpPath)
		return "", 0, "", errSizeMismatch(fmt.Sprintf("%s size is %d bytes, expected %d", sp.filename, written, *sp.sizeBytes))
	}
	sum := hex.EncodeToString(hasher.Sum(nil))
	if sp.sha256 != "" && !strings.EqualFold(sp.sha256, sum) {
		_ = os.Remove(tmpPath)
		return "", 0, "", errChecksumMismatch(fmt.Sprintf("%s checksum does not match expected sha256", sp.filename))
	}
	return tmpPath, written, sum, nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
