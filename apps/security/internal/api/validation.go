// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/jsonstrict"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/rule"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

type validationIssue struct {
	Field   string
	Reason  string
	Message string
}

func (v *validationIssue) apiError() *servicekit.APIError {
	return validationFailed(v.Field, v.Reason, v.Message)
}

func issueFromFieldError(err *domain.FieldError) *validationIssue {
	return &validationIssue{Field: err.Field, Reason: err.Reason, Message: err.Message}
}

func validationFailed(field, reason, message string) *servicekit.APIError {
	return servicekit.BadRequest("validation_failed", message).WithDetails(struct {
		Field  string `json:"field"`
		Reason string `json:"reason"`
	}{Field: field, Reason: reason})
}

func sortedKeys(obj map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(obj))
	for key := range obj {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func strictObjectIssue(err error) *validationIssue {
	return &validationIssue{Field: "", Reason: jsonstrict.Reason(err), Message: err.Error()}
}

func parseAdvisoryWrite(body []byte) (domain.AdvisoryInput, *validationIssue) {
	var input domain.AdvisoryInput
	obj, err := jsonstrict.DecodeObject(body)
	if err != nil {
		issue := strictObjectIssue(err)
		issue.Field = "body"
		return input, issue
	}
	allowed := map[string]struct{}{
		"title": {}, "summary": {}, "severity": {}, "impact": {}, "remediation": {}, "references": {},
	}
	for _, key := range sortedKeys(obj) {
		if _, ok := allowed[key]; !ok {
			return input, &validationIssue{Field: key, Reason: "unknown_field", Message: fmt.Sprintf("unknown field %q", key)}
		}
	}
	requiredString := func(key string) (string, *validationIssue) {
		raw, ok := obj[key]
		if !ok {
			return "", &validationIssue{Field: key, Reason: "required", Message: key + " is required"}
		}
		if jsonstrict.IsNull(raw) {
			return "", &validationIssue{Field: key, Reason: "invalid_type", Message: key + " must be a string"}
		}
		value, err := jsonstrict.DecodeString(raw)
		if err != nil {
			return "", &validationIssue{Field: key, Reason: "invalid_type", Message: key + " must be a string"}
		}
		return value, nil
	}
	title, issue := requiredString("title")
	if issue != nil {
		return input, issue
	}
	input.Title = title
	summary, issue := requiredString("summary")
	if issue != nil {
		return input, issue
	}
	input.Summary = summary
	severity, issue := requiredString("severity")
	if issue != nil {
		return input, issue
	}
	input.Severity = domain.AdvisorySeverity(severity)
	impact, issue := requiredString("impact")
	if issue != nil {
		return input, issue
	}
	input.Impact = impact
	remediation, issue := requiredString("remediation")
	if issue != nil {
		return input, issue
	}
	input.Remediation = remediation

	refsRaw, ok := obj["references"]
	if !ok {
		return input, &validationIssue{Field: "references", Reason: "required", Message: "references is required"}
	}
	if jsonstrict.IsNull(refsRaw) {
		return input, &validationIssue{Field: "references", Reason: "invalid_type", Message: "references must be an array of URL strings"}
	}
	items, err := jsonstrict.DecodeArray(refsRaw)
	if err != nil {
		return input, &validationIssue{Field: "references", Reason: "invalid_type", Message: "references must be an array of URL strings"}
	}
	if len(items) > domain.MaxReferences {
		return input, &validationIssue{Field: "references", Reason: "too_many", Message: fmt.Sprintf("references must contain at most %d URLs", domain.MaxReferences)}
	}
	refs := make([]string, 0, len(items))
	for i, item := range items {
		field := fmt.Sprintf("references[%d]", i)
		if jsonstrict.IsNull(item) {
			return input, &validationIssue{Field: field, Reason: "invalid_type", Message: "reference must be a string"}
		}
		ref, err := jsonstrict.DecodeString(item)
		if err != nil {
			return input, &validationIssue{Field: field, Reason: "invalid_type", Message: "reference must be a string"}
		}
		refs = append(refs, ref)
	}
	input.References = refs
	if err := input.Validate(); err != nil {
		return input, issueFromFieldError(err)
	}
	return input, nil
}

func parseRuleWrite(body []byte) (domain.RuleInput, *validationIssue) {
	var input domain.RuleInput
	obj, err := jsonstrict.DecodeObject(body)
	if err != nil {
		issue := strictObjectIssue(err)
		issue.Field = "body"
		return input, issue
	}
	allowed := map[string]struct{}{
		"advisory_id": {}, "action": {}, "match": {}, "remediation": {},
	}
	for _, key := range sortedKeys(obj) {
		if _, ok := allowed[key]; !ok {
			return input, &validationIssue{Field: key, Reason: "unknown_field", Message: fmt.Sprintf("unknown field %q", key)}
		}
	}
	requiredRaw := func(key string) (json.RawMessage, *validationIssue) {
		raw, ok := obj[key]
		if !ok {
			return nil, &validationIssue{Field: key, Reason: "required", Message: key + " is required"}
		}
		if jsonstrict.IsNull(raw) {
			return nil, &validationIssue{Field: key, Reason: "invalid_type", Message: key + " must not be null"}
		}
		return raw, nil
	}
	advisoryRaw, issue := requiredRaw("advisory_id")
	if issue != nil {
		return input, issue
	}
	advisoryID, err := jsonstrict.DecodeString(advisoryRaw)
	if err != nil {
		return input, &validationIssue{Field: "advisory_id", Reason: "invalid_type", Message: "advisory_id must be a string"}
	}
	input.AdvisoryID = advisoryID

	actionRaw, issue := requiredRaw("action")
	if issue != nil {
		return input, issue
	}
	action, err := jsonstrict.DecodeString(actionRaw)
	if err != nil {
		return input, &validationIssue{Field: "action", Reason: "invalid_type", Message: "action must be a string"}
	}
	input.Action = domain.Action(action)

	matchRaw, issue := requiredRaw("match")
	if issue != nil {
		return input, issue
	}
	expr, err := rule.Parse(matchRaw)
	if err != nil {
		var verr *rule.ValidationError
		if errors.As(err, &verr) {
			field := "match"
			if verr.Path != "" {
				field = "match." + verr.Path
			}
			return input, &validationIssue{Field: field, Reason: verr.Reason, Message: verr.Message}
		}
		return input, &validationIssue{Field: "match", Reason: "invalid_json", Message: err.Error()}
	}
	input.Match = expr

	remediationRaw, issue := requiredRaw("remediation")
	if issue != nil {
		return input, issue
	}
	remediation, issue := parseRemediationRaw(remediationRaw)
	if issue != nil {
		return input, issue
	}
	input.Remediation = remediation
	if err := input.Validate(); err != nil {
		return input, issueFromFieldError(err)
	}
	return input, nil
}

func parseRemediationRaw(raw []byte) (domain.Remediation, *validationIssue) {
	var out domain.Remediation
	obj, err := jsonstrict.DecodeObject(raw)
	if err != nil {
		issue := strictObjectIssue(err)
		issue.Field = "remediation"
		return out, issue
	}
	allowed := map[string]struct{}{
		"message": {}, "fixed_versions": {}, "disable_component": {}, "restore_hint": {}, "modpack_locked_hint": {},
	}
	for _, key := range sortedKeys(obj) {
		if _, ok := allowed[key]; !ok {
			return out, &validationIssue{Field: "remediation." + key, Reason: "unknown_field", Message: fmt.Sprintf("unknown field %q", key)}
		}
	}
	requiredString := func(key, field string) (string, *validationIssue) {
		valueRaw, ok := obj[key]
		if !ok {
			return "", &validationIssue{Field: field, Reason: "required", Message: field + " is required"}
		}
		if jsonstrict.IsNull(valueRaw) {
			return "", &validationIssue{Field: field, Reason: "invalid_type", Message: field + " must be a string"}
		}
		value, err := jsonstrict.DecodeString(valueRaw)
		if err != nil {
			return "", &validationIssue{Field: field, Reason: "invalid_type", Message: field + " must be a string"}
		}
		return value, nil
	}
	optionalString := func(key, field string) (string, *validationIssue) {
		valueRaw, ok := obj[key]
		if !ok {
			return "", nil
		}
		if jsonstrict.IsNull(valueRaw) {
			return "", &validationIssue{Field: field, Reason: "invalid_type", Message: field + " must be a string"}
		}
		value, err := jsonstrict.DecodeString(valueRaw)
		if err != nil {
			return "", &validationIssue{Field: field, Reason: "invalid_type", Message: field + " must be a string"}
		}
		return value, nil
	}
	message, issue := requiredString("message", "remediation.message")
	if issue != nil {
		return out, issue
	}
	out.Message = message

	if rawFixed, ok := obj["fixed_versions"]; ok {
		if jsonstrict.IsNull(rawFixed) {
			return out, &validationIssue{Field: "remediation.fixed_versions", Reason: "invalid_type", Message: "fixed_versions must be an array"}
		}
		items, err := jsonstrict.DecodeArray(rawFixed)
		if err != nil {
			return out, &validationIssue{Field: "remediation.fixed_versions", Reason: "invalid_type", Message: "fixed_versions must be an array"}
		}
		if len(items) > domain.MaxFixedVersions {
			return out, &validationIssue{Field: "remediation.fixed_versions", Reason: "too_many", Message: fmt.Sprintf("fixed_versions must contain at most %d entries", domain.MaxFixedVersions)}
		}
		out.FixedVersions = make([]domain.FixedVersion, 0, len(items))
		for i, itemRaw := range items {
			itemField := fmt.Sprintf("remediation.fixed_versions[%d]", i)
			if jsonstrict.IsNull(itemRaw) {
				return out, &validationIssue{Field: itemField, Reason: "invalid_type", Message: "fixed_versions entries must be objects"}
			}
			itemObj, err := jsonstrict.DecodeObject(itemRaw)
			if err != nil {
				return out, &validationIssue{Field: itemField, Reason: jsonstrict.Reason(err), Message: err.Error()}
			}
			for _, key := range sortedKeys(itemObj) {
				if key != "component" && key != "version" {
					return out, &validationIssue{Field: itemField + "." + key, Reason: "unknown_field", Message: fmt.Sprintf("unknown field %q", key)}
				}
			}
			componentRaw, ok := itemObj["component"]
			if !ok {
				return out, &validationIssue{Field: itemField + ".component", Reason: "required", Message: "component is required"}
			}
			if jsonstrict.IsNull(componentRaw) {
				return out, &validationIssue{Field: itemField + ".component", Reason: "invalid_type", Message: "component must be a string"}
			}
			component, err := jsonstrict.DecodeString(componentRaw)
			if err != nil {
				return out, &validationIssue{Field: itemField + ".component", Reason: "invalid_type", Message: "component must be a string"}
			}
			versionRaw, ok := itemObj["version"]
			if !ok {
				return out, &validationIssue{Field: itemField + ".version", Reason: "required", Message: "version is required"}
			}
			if jsonstrict.IsNull(versionRaw) {
				return out, &validationIssue{Field: itemField + ".version", Reason: "invalid_type", Message: "version must be a string"}
			}
			version, err := jsonstrict.DecodeString(versionRaw)
			if err != nil {
				return out, &validationIssue{Field: itemField + ".version", Reason: "invalid_type", Message: "version must be a string"}
			}
			out.FixedVersions = append(out.FixedVersions, domain.FixedVersion{Component: component, Version: version})
		}
	}

	if rawDisable, ok := obj["disable_component"]; ok {
		if jsonstrict.IsNull(rawDisable) {
			return out, &validationIssue{Field: "remediation.disable_component", Reason: "invalid_type", Message: "disable_component must be an object"}
		}
		dcObj, err := jsonstrict.DecodeObject(rawDisable)
		if err != nil {
			return out, &validationIssue{Field: "remediation.disable_component", Reason: jsonstrict.Reason(err), Message: err.Error()}
		}
		for _, key := range sortedKeys(dcObj) {
			switch key {
			case "component", "mod_id", "loader_type", "hint":
			default:
				return out, &validationIssue{Field: "remediation.disable_component." + key, Reason: "unknown_field", Message: fmt.Sprintf("unknown field %q", key)}
			}
		}
		componentRaw, ok := dcObj["component"]
		if !ok {
			return out, &validationIssue{Field: "remediation.disable_component.component", Reason: "required", Message: "component is required"}
		}
		if jsonstrict.IsNull(componentRaw) {
			return out, &validationIssue{Field: "remediation.disable_component.component", Reason: "invalid_type", Message: "component must be a string"}
		}
		component, err := jsonstrict.DecodeString(componentRaw)
		if err != nil {
			return out, &validationIssue{Field: "remediation.disable_component.component", Reason: "invalid_type", Message: "component must be a string"}
		}
		dc := &domain.DisableComponent{Component: component}
		for _, key := range []string{"mod_id", "loader_type", "hint"} {
			valueRaw, present := dcObj[key]
			if !present {
				continue
			}
			field := "remediation.disable_component." + key
			if jsonstrict.IsNull(valueRaw) {
				return out, &validationIssue{Field: field, Reason: "invalid_type", Message: key + " must be a string"}
			}
			value, err := jsonstrict.DecodeString(valueRaw)
			if err != nil {
				return out, &validationIssue{Field: field, Reason: "invalid_type", Message: key + " must be a string"}
			}
			switch key {
			case "mod_id":
				if component != rule.ComponentMod {
					return out, &validationIssue{Field: field, Reason: "unexpected_field", Message: "mod_id is only allowed when component is mod"}
				}
				dc.ModID = value
			case "loader_type":
				if component != rule.ComponentLoader {
					return out, &validationIssue{Field: field, Reason: "unexpected_field", Message: "loader_type is only allowed when component is loader"}
				}
				dc.LoaderType = value
			case "hint":
				dc.Hint = value
			}
		}
		out.DisableComponent = dc
	}

	restoreHint, issue := optionalString("restore_hint", "remediation.restore_hint")
	if issue != nil {
		return out, issue
	}
	out.RestoreHint = restoreHint
	modpackHint, issue := optionalString("modpack_locked_hint", "remediation.modpack_locked_hint")
	if issue != nil {
		return out, issue
	}
	out.ModpackLockedHint = modpackHint
	return out, nil
}
