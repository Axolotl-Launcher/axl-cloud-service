// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package domain

import "strings"

// LegacyUpdaterPlatforms is the set of Tauri target platform identifiers.
var LegacyUpdaterPlatforms = map[string]bool{
	"windows-x86_64":  true,
	"windows-aarch64": true,
	"linux-x86_64":    true,
	"linux-aarch64":   true,
	"darwin-x86_64":   true,
	"darwin-aarch64":  true,
}

// LegacyPlatform maps the v1 platform id to the legacy package platform id.
func LegacyPlatform(platform string) string {
	switch platform {
	case PlatformDarwin:
		return "macos"
	default:
		return platform
	}
}

func isUniversalDarwin(a Artifact) bool {
	return a.Architecture == ArchUniversal &&
		(a.Platform == PlatformDarwin || a.Platform == "darwin-aarch64")
}

func updaterSimpleTargets(a Artifact) []string {
	if len(a.TargetPlatforms) > 0 {
		return append([]string(nil), a.TargetPlatforms...)
	}
	if LegacyUpdaterPlatforms[a.Platform] {
		return []string{a.Platform}
	}
	switch a.Platform {
	case PlatformWindows, PlatformLinux, PlatformDarwin:
		arch := a.Architecture
		if arch == ArchUniversal {
			if a.Platform == PlatformDarwin {
				return []string{"darwin-aarch64"}
			}
			arch = ArchX8664
		}
		if arch == "" {
			arch = ArchX8664
		}
		return []string{a.Platform + "-" + arch}
	default:
		if a.Platform == "" {
			return nil
		}
		return []string{a.Platform}
	}
}

// LegacyArtifactTargets resolves the target platforms of an artifact using
// the legacy rules: explicit target_platforms win, a universal macOS updater
// maps to both Darwin architectures unless another updater in the same version
// already claims darwin-x86_64, and other artifacts expose their own platform.
func LegacyArtifactTargets(all []Artifact, idx int) []string {
	if idx < 0 || idx >= len(all) {
		return nil
	}
	a := all[idx]
	if len(a.TargetPlatforms) > 0 {
		return append([]string(nil), a.TargetPlatforms...)
	}
	if a.Kind != "updater" {
		if a.Platform == "" {
			return []string{}
		}
		return []string{LegacyPlatform(a.Platform)}
	}
	if isUniversalDarwin(a) {
		for j := range all {
			if j == idx {
				continue
			}
			b := all[j]
			if b.Kind != "updater" {
				continue
			}
			targets := updaterSimpleTargets(b)
			for _, p := range targets {
				if p == "darwin-x86_64" {
					return []string{"darwin-aarch64"}
				}
			}
			if isUniversalDarwin(b) && j < idx {
				return []string{"darwin-aarch64"}
			}
		}
		return []string{"darwin-aarch64", "darwin-x86_64"}
	}
	return updaterSimpleTargets(a)
}

// LegacyArtifactPlatform returns the platform field for legacy responses.
func LegacyArtifactPlatform(a Artifact) string {
	if a.Kind != "updater" {
		return LegacyPlatform(a.Platform)
	}
	if LegacyUpdaterPlatforms[a.Platform] {
		return a.Platform
	}
	switch a.Platform {
	case PlatformWindows, PlatformLinux, PlatformDarwin:
		if isUniversalDarwin(a) {
			return "darwin-aarch64"
		}
		arch := a.Architecture
		if arch == "" || arch == ArchUniversal {
			arch = ArchX8664
		}
		return a.Platform + "-" + arch
	default:
		return a.Platform
	}
}

// LegacyUpdaterSupports reports whether an updater artifact can serve the
// given Tauri target platform and architecture.
func LegacyUpdaterSupports(platform, architecture string) bool {
	return LegacyUpdaterPlatforms[platform] &&
		(strings.HasSuffix(platform, "-"+architecture) ||
			(architecture == ArchUniversal && strings.HasPrefix(platform, "darwin-")))
}
