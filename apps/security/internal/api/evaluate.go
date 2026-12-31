// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/rule"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

const (
	maxInventoryVersionLen = 128
	maxInventoryIDLen      = 128
	maxInventoryMods       = 10000
	maxEvaluateRuleIDs     = 500
)

type evaluateRequest struct {
	Inventory *inventoryInput `json:"inventory"`
	RuleIDs   *[]string       `json:"rule_ids"`
}

type inventoryInput struct {
	Minecraft *minecraftInput `json:"minecraft"`
	Loader    *loaderInput    `json:"loader"`
	Mods      []modInput      `json:"mods"`
}

type minecraftInput struct {
	Version *string `json:"version"`
}

type loaderInput struct {
	Type    *string `json:"type"`
	Version *string `json:"version"`
}

type modInput struct {
	ID      *string `json:"id"`
	Version *string `json:"version"`
}

type evaluateMatchDTO struct {
	RuleID      string              `json:"rule_id"`
	AdvisoryID  string              `json:"advisory_id"`
	Action      string              `json:"action"`
	Remediation domain.Remediation  `json:"remediation"`
	Advisory    evaluateAdvisoryDTO `json:"advisory"`
}

type evaluateAdvisoryDTO struct {
	Title       string `json:"title"`
	Severity    string `json:"severity"`
	Remediation string `json:"remediation"`
}

type evaluateResponseDTO struct {
	Matches []evaluateMatchDTO `json:"matches"`
	Action  *string            `json:"action"`
}

func validateInventory(inventory *inventoryInput) (rule.Inventory, *servicekit.APIError) {
	var out rule.Inventory
	if inventory == nil {
		return out, validationFailed("inventory", "required", "inventory is required.")
	}
	if inventory.Minecraft == nil {
		return out, validationFailed("inventory.minecraft", "required", "inventory.minecraft is required.")
	}
	if inventory.Minecraft.Version == nil || strings.TrimSpace(*inventory.Minecraft.Version) == "" {
		return out, validationFailed("inventory.minecraft.version", "required", "inventory.minecraft.version is required.")
	}
	if utf8.RuneCountInString(*inventory.Minecraft.Version) > maxInventoryVersionLen {
		return out, validationFailed("inventory.minecraft.version", "too_long", "inventory.minecraft.version is too long.")
	}
	out.Minecraft = *inventory.Minecraft.Version
	if inventory.Loader != nil {
		if inventory.Loader.Type == nil || strings.TrimSpace(*inventory.Loader.Type) == "" {
			return out, validationFailed("inventory.loader.type", "required", "inventory.loader.type is required.")
		}
		if inventory.Loader.Version == nil || strings.TrimSpace(*inventory.Loader.Version) == "" {
			return out, validationFailed("inventory.loader.version", "required", "inventory.loader.version is required.")
		}
		if utf8.RuneCountInString(*inventory.Loader.Type) > maxInventoryVersionLen {
			return out, validationFailed("inventory.loader.type", "too_long", "inventory.loader.type is too long.")
		}
		if utf8.RuneCountInString(*inventory.Loader.Version) > maxInventoryVersionLen {
			return out, validationFailed("inventory.loader.version", "too_long", "inventory.loader.version is too long.")
		}
		out.HasLoader = true
		out.LoaderType = *inventory.Loader.Type
		out.LoaderVersion = *inventory.Loader.Version
	}
	if len(inventory.Mods) > maxInventoryMods {
		return out, validationFailed("inventory.mods", "too_many", "inventory.mods contains too many entries.")
	}
	if len(inventory.Mods) > 0 {
		out.Mods = make([]rule.Mod, 0, len(inventory.Mods))
	}
	for i, mod := range inventory.Mods {
		field := fmt.Sprintf("inventory.mods[%d]", i)
		if mod.ID == nil || strings.TrimSpace(*mod.ID) == "" {
			return out, validationFailed(field+".id", "required", "mod id is required.")
		}
		if mod.Version == nil || strings.TrimSpace(*mod.Version) == "" {
			return out, validationFailed(field+".version", "required", "mod version is required.")
		}
		if utf8.RuneCountInString(*mod.ID) > maxInventoryIDLen {
			return out, validationFailed(field+".id", "too_long", "mod id is too long.")
		}
		if utf8.RuneCountInString(*mod.Version) > maxInventoryVersionLen {
			return out, validationFailed(field+".version", "too_long", "mod version is too long.")
		}
		out.Mods = append(out.Mods, rule.Mod{ID: *mod.ID, Version: *mod.Version})
	}
	return out, nil
}

func (h *Handler) adminEvaluate(c *echo.Context) error {
	var req evaluateRequest
	if apiErr := decodeStrictBody(c, &req); apiErr != nil {
		return apiErr
	}
	inventory, apiErr := validateInventory(req.Inventory)
	if apiErr != nil {
		return apiErr
	}
	var requested map[string]bool
	if req.RuleIDs != nil {
		if len(*req.RuleIDs) > maxEvaluateRuleIDs {
			return validationFailed("rule_ids", "too_many", "rule_ids contains too many entries.")
		}
		requested = make(map[string]bool, len(*req.RuleIDs))
		for i, ruleID := range *req.RuleIDs {
			field := fmt.Sprintf("rule_ids[%d]", i)
			if strings.TrimSpace(ruleID) == "" {
				return validationFailed(field, "required", "rule_ids entries must not be empty.")
			}
			if utf8.RuneCountInString(ruleID) > domain.MaxRuleIDLen {
				return validationFailed(field, "too_long", "rule_ids entries must be at most 100 characters.")
			}
			requested[ruleID] = true
		}
	}
	ctx := c.Request().Context()
	rules, err := h.store.ListRules(ctx)
	if err != nil {
		return err
	}
	advisories, err := h.store.ListAdvisories(ctx)
	if err != nil {
		return err
	}
	advisoryByID := make(map[string]domain.Advisory, len(advisories))
	for _, advisory := range advisories {
		advisoryByID[advisory.ID] = advisory
	}
	if requested != nil {
		known := make(map[string]bool, len(rules))
		for _, r := range rules {
			known[r.ID] = true
		}
		for i := range *req.RuleIDs {
			ruleID := (*req.RuleIDs)[i]
			if !known[ruleID] {
				return servicekit.NotFound("rule_not_found", fmt.Sprintf("Rule %q does not exist.", ruleID))
			}
		}
	}

	matches := make([]evaluateMatchDTO, 0)
	actions := make([]domain.Action, 0)
	for _, r := range rules {
		if r.Status != domain.RuleStatusActive {
			continue
		}
		if requested != nil && !requested[r.ID] {
			continue
		}
		advisory, ok := advisoryByID[r.AdvisoryID]
		if !ok || advisory.Status == domain.AdvisoryStatusRevoked {
			continue
		}
		if !r.Match.Eval(inventory) {
			continue
		}
		matches = append(matches, evaluateMatchDTO{
			RuleID:      r.ID,
			AdvisoryID:  r.AdvisoryID,
			Action:      string(r.Action),
			Remediation: r.Remediation,
			Advisory: evaluateAdvisoryDTO{
				Title:       advisory.Title,
				Severity:    string(advisory.Severity),
				Remediation: advisory.Remediation,
			},
		})
		actions = append(actions, r.Action)
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].RuleID < matches[j].RuleID })
	var actionPtr *string
	if best, ok := domain.HighestAction(actions); ok {
		value := string(best)
		actionPtr = &value
	}
	return writeJSON(c, http.StatusOK, evaluateResponseDTO{Matches: matches, Action: actionPtr})
}
