// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package rule

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
)

func mustParse(t *testing.T, raw string) Expr {
	t.Helper()
	expr, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse(%s) error: %v", raw, err)
	}
	return expr
}

func TestParseAndMarshalRoundTrip(t *testing.T) {
	cases := []string{
		`{"predicate":{"component":"minecraft","version_range":">=1.20.1 <1.21.0"}}`,
		`{"predicate":{"component":"loader","loader_type":"fabric","version_range":"^0.15.0"}}`,
		`{"predicate":{"component":"mod","mod_id":"a","version_range":"1.0.0"}}`,
		`{"all":[{"predicate":{"component":"minecraft","version_range":"1.20.1"}},{"any":[{"predicate":{"component":"mod","mod_id":"a","version_range":">=1.0.0"}},{"not":{"predicate":{"component":"loader","loader_type":"forge","version_range":"<47.0.0"}}}]}]}`,
	}
	for _, raw := range cases {
		expr := mustParse(t, raw)
		encoded, err := json.Marshal(expr)
		if err != nil {
			t.Fatalf("marshal %s: %v", raw, err)
		}
		var want, got any
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(encoded, &got); err != nil {
			t.Fatalf("unmarshal encoded %s: %v", encoded, err)
		}
		wantJSON, _ := json.Marshal(want)
		gotJSON, _ := json.Marshal(got)
		if string(wantJSON) != string(gotJSON) {
			t.Fatalf("round trip mismatch:\n in: %s\nout: %s", wantJSON, gotJSON)
		}
		var decoded Expr
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatalf("unmarshal into Expr: %v", err)
		}
		if !decoded.Eval(Inventory{Minecraft: "1.20.1", HasLoader: true, LoaderType: "fabric", LoaderVersion: "0.15.2", Mods: []Mod{{ID: "a", Version: "1.0.0"}}}) {
			t.Fatalf("decoded expression should evaluate true for matching inventory")
		}
	}
}

func TestValidationErrors(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		reason string
		path   string
	}{
		{"bad json", `{`, "invalid_json", ""},
		{"not object", `[]`, "invalid_type", ""},
		{"empty object", `{}`, "missing_variant", ""},
		{"unknown field", `{"foo":1}`, "unknown_field", ""},
		{"multiple variants", `{"all":[{"predicate":{"component":"minecraft","version_range":"1.0.0"}}],"any":[{"predicate":{"component":"minecraft","version_range":"1.0.0"}}]}`, "multiple_variants", ""},
		{"duplicate field", `{"all":[{"predicate":{"component":"minecraft","version_range":"1.0.0"}}],"all":[{"predicate":{"component":"minecraft","version_range":"1.0.0"}}]}`, "duplicate_field", ""},
		{"empty all", `{"all":[]}`, "empty_expression", "all"},
		{"empty any", `{"any":[]}`, "empty_expression", "any"},
		{"all not array", `{"all":{}}`, "invalid_type", "all"},
		{"any null", `{"any":null}`, "invalid_type", "any"},
		{"not null", `{"not":null}`, "invalid_type", "not"},
		{"not array", `{"not":[]}`, "invalid_type", "not"},
		{"predicate null", `{"predicate":null}`, "invalid_type", "predicate"},
		{"predicate unknown field", `{"predicate":{"component":"minecraft","version_range":"1.0.0","extra":true}}`, "unknown_field", "predicate"},
		{"missing component", `{"predicate":{"version_range":"1.0.0"}}`, "missing_field", "predicate.component"},
		{"bad component", `{"predicate":{"component":"java","version_range":"1.0.0"}}`, "invalid_component", "predicate.component"},
		{"component not string", `{"predicate":{"component":1,"version_range":"1.0.0"}}`, "invalid_type", "predicate.component"},
		{"missing version range", `{"predicate":{"component":"minecraft"}}`, "missing_field", "predicate.version_range"},
		{"empty version range", `{"predicate":{"component":"minecraft","version_range":""}}`, "invalid_version_range", "predicate.version_range"},
		{"bad version range missing operand", `{"predicate":{"component":"minecraft","version_range":">=1.20.1 <"}}`, "invalid_version_range", "predicate.version_range"},
		{"bad version range loose v", `{"predicate":{"component":"minecraft","version_range":"v1.2.3"}}`, "invalid_version_range", "predicate.version_range"},
		{"bad version range not equal", `{"predicate":{"component":"minecraft","version_range":"!=1.2.3"}}`, "invalid_version_range", "predicate.version_range"},
		{"bad version range arrow op", `{"predicate":{"component":"minecraft","version_range":"=>1.2.3"}}`, "invalid_version_range", "predicate.version_range"},
		{"bad version range comma", `{"predicate":{"component":"minecraft","version_range":">=1.2.3, <2.0.0"}}`, "invalid_version_range", "predicate.version_range"},
		{"bad version range double or", `{"predicate":{"component":"minecraft","version_range":"1.0.0 || || 2.0.0"}}`, "invalid_version_range", "predicate.version_range"},
		{"bad version range partial hyphen", `{"predicate":{"component":"minecraft","version_range":"1.2 - 2.0.0"}}`, "invalid_version_range", "predicate.version_range"},
		{"bad version range leading zero", `{"predicate":{"component":"minecraft","version_range":">=01.2.3"}}`, "invalid_version_range", "predicate.version_range"},
		{"bad version range too long", `{"predicate":{"component":"minecraft","version_range":"` + strings.Repeat("1", 257) + `"}}`, "invalid_version_range", "predicate.version_range"},
		{"minecraft with loader_type", `{"predicate":{"component":"minecraft","loader_type":"fabric","version_range":"1.0.0"}}`, "unexpected_field", "predicate.loader_type"},
		{"minecraft with mod_id", `{"predicate":{"component":"minecraft","mod_id":"a","version_range":"1.0.0"}}`, "unexpected_field", "predicate.mod_id"},
		{"loader missing loader_type", `{"predicate":{"component":"loader","version_range":"1.0.0"}}`, "missing_field", "predicate.loader_type"},
		{"loader bad loader_type", `{"predicate":{"component":"loader","loader_type":"unknown","version_range":"1.0.0"}}`, "invalid_loader_type", "predicate.loader_type"},
		{"loader with mod_id", `{"predicate":{"component":"loader","loader_type":"fabric","mod_id":"a","version_range":"1.0.0"}}`, "unexpected_field", "predicate.mod_id"},
		{"mod missing mod_id", `{"predicate":{"component":"mod","version_range":"1.0.0"}}`, "missing_field", "predicate.mod_id"},
		{"mod bad mod_id charset", `{"predicate":{"component":"mod","mod_id":"bad mod!","version_range":"1.0.0"}}`, "invalid_mod_id", "predicate.mod_id"},
		{"mod bad mod_id leading dash", `{"predicate":{"component":"mod","mod_id":"-bad","version_range":"1.0.0"}}`, "invalid_mod_id", "predicate.mod_id"},
		{"mod bad mod_id too long", `{"predicate":{"component":"mod","mod_id":"` + strings.Repeat("a", 129) + `","version_range":"1.0.0"}}`, "invalid_mod_id", "predicate.mod_id"},
		{"mod with loader_type", `{"predicate":{"component":"mod","mod_id":"a","loader_type":"fabric","version_range":"1.0.0"}}`, "unexpected_field", "predicate.loader_type"},
		{"deep nesting", strings.Repeat(`{"not":`, MaxDepth) + `{"predicate":{"component":"minecraft","version_range":"1.0.0"}}` + strings.Repeat(`}`, MaxDepth), "depth_exceeded", ""},
		{"too many nodes", `{"any":[` + strings.TrimSuffix(strings.Repeat(`{"predicate":{"component":"minecraft","version_range":"1.0.0"}},`, MaxNodes), ",") + `]}`, "too_many_nodes", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.raw))
			if err == nil {
				t.Fatalf("expected error for %s", tc.raw)
			}
			var verr *ValidationError
			if !errors.As(err, &verr) {
				t.Fatalf("expected *ValidationError, got %T: %v", err, err)
			}
			if verr.Reason != tc.reason {
				t.Fatalf("reason = %q, want %q (err: %v)", verr.Reason, tc.reason, err)
			}
			if tc.path != "" && verr.Path != tc.path {
				t.Fatalf("path = %q, want %q (err: %v)", verr.Path, tc.path, err)
			}
		})
	}
}

func TestDepthLimitBoundary(t *testing.T) {
	leaf := `{"predicate":{"component":"minecraft","version_range":"1.0.0"}}`
	// 31 wrappers + leaf = depth 32, allowed.
	ok := strings.Repeat(`{"not":`, MaxDepth-1) + leaf + strings.Repeat(`}`, MaxDepth-1)
	if _, err := Parse([]byte(ok)); err != nil {
		t.Fatalf("depth %d should be allowed: %v", MaxDepth, err)
	}
	// 32 wrappers + leaf = depth 33, rejected.
	tooDeep := strings.Repeat(`{"not":`, MaxDepth) + leaf + strings.Repeat(`}`, MaxDepth)
	if _, err := Parse([]byte(tooDeep)); err == nil {
		t.Fatal("depth 33 should be rejected")
	} else {
		var verr *ValidationError
		if !errors.As(err, &verr) || verr.Reason != "depth_exceeded" {
			t.Fatalf("expected depth_exceeded, got %v", err)
		}
	}
}

func TestNodeLimitBoundary(t *testing.T) {
	leaf := `{"predicate":{"component":"minecraft","version_range":"1.0.0"}}`
	makeTree := func(leaves int) string {
		return `{"any":[` + strings.TrimSuffix(strings.Repeat(leaf+",", leaves), ",") + `]}`
	}
	// 1 root + 255 leaves = 256 nodes, allowed.
	if _, err := Parse([]byte(makeTree(MaxNodes - 1))); err != nil {
		t.Fatalf("256 nodes should be allowed: %v", err)
	}
	// 1 root + 256 leaves = 257 nodes, rejected.
	_, err := Parse([]byte(makeTree(MaxNodes)))
	if err == nil {
		t.Fatal("257 nodes should be rejected")
	}
	var verr *ValidationError
	if !errors.As(err, &verr) || verr.Reason != "too_many_nodes" {
		t.Fatalf("expected too_many_nodes, got %v", err)
	}
}

func TestVersionRangeSemantics(t *testing.T) {
	cases := []struct {
		expr    string
		version string
		want    bool
	}{
		{"1.2.3", "1.2.3", true},
		{"1.2.3", "1.2.3+build.5", true},
		{"=1.2.3", "1.2.3", true},
		{"=1.2.3+other", "1.2.3", true},
		{"1.2.3", "1.2.4", false},
		{">=1.20.1 <1.21.0", "1.20.1", true},
		{">=1.20.1 <1.21.0", "1.21.0", false},
		{">=1.20.1 <1.21.0", "1.20.6+build.7", true},
		{">1.20.1", "1.20.1", false},
		{"<=1.20.1", "1.20.1", true},
		{"<1.16.5 || >=1.20.1", "1.20.1", true},
		{"<1.16.5 || >=1.20.1", "1.16.5", false},
		{"1.20.1 - 1.20.4", "1.20.1", true},
		{"1.20.1 - 1.20.4", "1.20.4", true},
		{"1.20.1 - 1.20.4", "1.20.5", false},
		{"^1.2.3", "1.9.4", true},
		{"^1.2.3", "2.0.0", false},
		{"^0.2.3", "0.2.9", true},
		{"^0.2.3", "0.3.0", false},
		{"~1.2.3", "1.2.9", true},
		{"~1.2.3", "1.3.0", false},
		{"1.2.x", "1.2.9", true},
		{"1.2.x", "1.3.0", false},
		{"1.x", "1.9.0", true},
		{"*", "9.9.9", true},
		{"1.2", "1.2.9", true},
		{"1.2", "1.3.0", false},
		{">=1.20.0", "1.20.1-beta.1", false},
		{">=2.0.0-beta.1 <2.0.0", "2.0.0-beta.2", true},
		{">=2.0.0-beta.1 <2.0.0", "2.0.0", false},
		{">=2.0.0-beta.1 <2.0.0", "2.0.0-alpha.1", false},
		{"1.20.x", "1.20.4", true},
	}
	for _, tc := range cases {
		constraint, err := ParseVersionRange(tc.expr)
		if err != nil {
			t.Fatalf("ParseVersionRange(%q) error: %v", tc.expr, err)
		}
		version, err := semver.StrictNewVersion(tc.version)
		if err != nil {
			t.Fatalf("StrictNewVersion(%q): %v", tc.version, err)
		}
		if got := constraint.Check(version); got != tc.want {
			t.Errorf("range %q check %q = %v, want %v", tc.expr, tc.version, got, tc.want)
		}
	}
}

func TestVersionRangeRejectsLooseSyntax(t *testing.T) {
	bad := []string{
		"",
		"   ",
		">=1.2.3 <",
		"v1.2.3",
		"=v1.2.3",
		"!=1.2.3",
		"=>1.2.3",
		"=<1.2.3",
		"~>1.2.3",
		"==1.2.3",
		">=1.2.3, <2.0.0",
		"1.2.3 ||",
		"|| 1.2.3",
		"1.2.3 || || 2.0.0",
		"1.2 - 2.0.0",
		"1.2.3 - 2.0.0 - 3.0.0",
		">=1.2.3 - 2.0.0",
		"01.2.3",
		"1.02.3",
		"1.2.03",
		"1.2.3.4",
		"1..3",
		"1.x.3",
		"x.2.3",
		"^1.2.3 <",
		"1.2.3+bad build",
		"1.2.3-",
		"1.2.3+",
		"1.2.3-alpha..1",
		"1.2.3-01",
		">=*",
		"^*",
		"~\t1.2.3",
		strings.Repeat("1", 257),
	}
	for _, expr := range bad {
		if _, err := ParseVersionRange(expr); err == nil {
			t.Errorf("ParseVersionRange(%q) should fail", expr)
		}
	}
}

func TestEvalSemantics(t *testing.T) {
	inv := Inventory{
		Minecraft:     "1.20.1",
		HasLoader:     true,
		LoaderType:    "fabric",
		LoaderVersion: "0.15.0",
		Mods: []Mod{
			{ID: "alpha-mod", Version: "1.0.0"},
			{ID: "Example-Mod", Version: "2.4.0+meta"},
		},
	}
	expr := mustParse(t, `{"all":[
		{"predicate":{"component":"minecraft","version_range":">=1.20.1 <1.21.0"}},
		{"predicate":{"component":"loader","loader_type":"fabric","version_range":"^0.15.0"}},
		{"any":[
			{"predicate":{"component":"mod","mod_id":"example-mod","version_range":"^2.4.0"}},
			{"predicate":{"component":"mod","mod_id":"alpha-mod","version_range":"^9.0.0"}}
		]},
		{"not":{"predicate":{"component":"loader","loader_type":"forge","version_range":">=0.0.0"}}}
	]}`)
	if !expr.Eval(inv) {
		t.Fatal("expected expression to match")
	}
	// Loader type comparison is case-insensitive.
	upper := inv
	upper.LoaderType = "FABRIC"
	if !expr.Eval(upper) {
		t.Fatal("loader type comparison should be case-insensitive")
	}
	// Missing loader never matches a loader predicate.
	noLoader := inv
	noLoader.HasLoader = false
	if expr.Eval(noLoader) {
		t.Fatal("missing loader must not match")
	}
	// A mod whose version is not strict SemVer is skipped, but other mods can match.
	weird := inv
	weird.Mods = []Mod{{ID: "example-mod", Version: "latest"}}
	if expr.Eval(weird) {
		t.Fatal("non-semver mod version must not match")
	}
	// Multiple mods: the matching one is found regardless of order.
	if !mustParse(t, `{"predicate":{"component":"mod","mod_id":"alpha-mod","version_range":"1.0.0"}}`).Eval(inv) {
		t.Fatal("mod leaf should match any installed mod")
	}
	// Missing mod does not match.
	if mustParse(t, `{"predicate":{"component":"mod","mod_id":"absent","version_range":">=0.0.0"}}`).Eval(inv) {
		t.Fatal("absent mod must not match")
	}
}

func TestValidators(t *testing.T) {
	goodMods := []string{"a", "example-mod", "Example_Mod.1", strings.Repeat("a", 128)}
	for _, id := range goodMods {
		if !IsValidModID(id) {
			t.Errorf("expected valid mod id %q", id)
		}
	}
	badMods := []string{"", "-bad", ".bad", "_bad", "bad mod", "bad/mod", "bad:mod", strings.Repeat("a", 129)}
	for _, id := range badMods {
		if IsValidModID(id) {
			t.Errorf("expected invalid mod id %q", id)
		}
	}
	for _, loader := range []string{"fabric", "forge", "neoforge", "quilt", "liteloader", "rift"} {
		if !IsAllowedLoaderType(loader) {
			t.Errorf("expected allowed loader type %q", loader)
		}
	}
	for _, loader := range []string{"", "Fabric", "vanilla", "unknown"} {
		if IsAllowedLoaderType(loader) {
			t.Errorf("expected disallowed loader type %q", loader)
		}
	}
	if IsStrictSemVer("v1.2.3") || !IsStrictSemVer("1.2.3-beta.1+build.4") || IsStrictSemVer("1.2") {
		t.Fatal("IsStrictSemVer returned unexpected result")
	}
}
