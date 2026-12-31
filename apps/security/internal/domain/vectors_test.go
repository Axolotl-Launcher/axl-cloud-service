// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package domain

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/rule"
)

type vectorFile struct {
	Version int          `json:"version"`
	Cases   []vectorCase `json:"cases"`
}

type vectorRule struct {
	ID     string          `json:"id"`
	Action string          `json:"action"`
	Match  json.RawMessage `json:"match"`
}

type vectorCase struct {
	Name      string       `json:"name"`
	Rule      *vectorRule  `json:"rule"`
	Rules     []vectorRule `json:"rules"`
	Inventory struct {
		Minecraft struct {
			Version string `json:"version"`
		} `json:"minecraft"`
		Loader *struct {
			Type    string `json:"type"`
			Version string `json:"version"`
		} `json:"loader"`
		Mods []struct {
			ID      string `json:"id"`
			Version string `json:"version"`
		} `json:"mods"`
	} `json:"inventory"`
	Expected struct {
		MatchedRuleIDs []string `json:"matched_rule_ids"`
		Action         *string  `json:"action"`
		Error          string   `json:"error"`
	} `json:"expected"`
}

func (c vectorCase) rules() []vectorRule {
	if len(c.Rules) > 0 {
		return c.Rules
	}
	if c.Rule != nil {
		r := *c.Rule
		if r.ID == "" {
			r.ID = "rule"
		}
		if r.Action == "" {
			r.Action = "warn"
		}
		return []vectorRule{r}
	}
	return nil
}

func (c vectorCase) inventory() rule.Inventory {
	inv := rule.Inventory{Minecraft: c.Inventory.Minecraft.Version}
	if c.Inventory.Loader != nil {
		inv.HasLoader = true
		inv.LoaderType = c.Inventory.Loader.Type
		inv.LoaderVersion = c.Inventory.Loader.Version
	}
	for _, mod := range c.Inventory.Mods {
		inv.Mods = append(inv.Mods, rule.Mod{ID: mod.ID, Version: mod.Version})
	}
	return inv
}

// TestSharedEvaluationVectors runs every case of the repository-wide shared
// test vector file through the security service evaluator.
func TestSharedEvaluationVectors(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "packages", "contracts", "testdata", "security-eval-vectors.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read shared vectors %s: %v", path, err)
	}
	var file vectorFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse shared vectors: %v", err)
	}
	if file.Version != 1 {
		t.Fatalf("unsupported vectors version %d", file.Version)
	}
	if len(file.Cases) < 15 {
		t.Fatalf("expected at least 15 shared vectors, got %d", len(file.Cases))
	}
	seenNames := map[string]bool{}
	for _, tc := range file.Cases {
		tc := tc
		if tc.Name == "" {
			t.Fatal("vector case with empty name")
		}
		if seenNames[tc.Name] {
			t.Fatalf("duplicate vector case name %q", tc.Name)
		}
		seenNames[tc.Name] = true
		t.Run(tc.Name, func(t *testing.T) {
			rules := tc.rules()
			if len(rules) == 0 {
				t.Fatal("vector case must contain rule or rules")
			}
			type parsedRule struct {
				id     string
				action Action
				expr   rule.Expr
			}
			parsed := make([]parsedRule, 0, len(rules))
			var firstErr error
			seenRuleIDs := map[string]bool{}
			for _, rawRule := range rules {
				if rawRule.ID == "" {
					t.Fatalf("rule has empty id")
				}
				if seenRuleIDs[rawRule.ID] {
					t.Fatalf("duplicate rule id %q", rawRule.ID)
				}
				seenRuleIDs[rawRule.ID] = true
				expr, err := rule.Parse(rawRule.Match)
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				parsed = append(parsed, parsedRule{id: rawRule.ID, action: Action(rawRule.Action), expr: expr})
			}
			if tc.Expected.Error != "" {
				if firstErr == nil {
					t.Fatalf("expected error %q, but all rules parsed", tc.Expected.Error)
				}
				var verr *rule.ValidationError
				if !errors.As(firstErr, &verr) {
					t.Fatalf("expected *rule.ValidationError, got %T: %v", firstErr, firstErr)
				}
				if verr.Reason != tc.Expected.Error {
					t.Fatalf("error reason = %q, want %q (%v)", verr.Reason, tc.Expected.Error, firstErr)
				}
				return
			}
			if firstErr != nil {
				t.Fatalf("unexpected rule parse error: %v", firstErr)
			}
			inv := tc.inventory()
			matched := make([]string, 0)
			actions := make([]Action, 0)
			for _, pr := range parsed {
				if pr.expr.Eval(inv) {
					matched = append(matched, pr.id)
					actions = append(actions, pr.action)
				}
			}
			sort.Strings(matched)
			wantMatched := append([]string{}, tc.Expected.MatchedRuleIDs...)
			if wantMatched == nil {
				wantMatched = []string{}
			}
			if len(matched) != len(wantMatched) {
				t.Fatalf("matched_rule_ids = %v, want %v", matched, wantMatched)
			}
			for i := range matched {
				if matched[i] != wantMatched[i] {
					t.Fatalf("matched_rule_ids = %v, want %v", matched, wantMatched)
				}
			}
			var gotAction *string
			if best, ok := HighestAction(actions); ok {
				value := string(best)
				gotAction = &value
			}
			switch {
			case tc.Expected.Action == nil && gotAction != nil:
				t.Fatalf("action = %q, want null", *gotAction)
			case tc.Expected.Action != nil && gotAction == nil:
				t.Fatalf("action = null, want %q", *tc.Expected.Action)
			case tc.Expected.Action != nil && *tc.Expected.Action != *gotAction:
				t.Fatalf("action = %q, want %q", *gotAction, *tc.Expected.Action)
			}
		})
	}
}
