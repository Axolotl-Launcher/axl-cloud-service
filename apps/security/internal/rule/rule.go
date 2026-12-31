// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package rule implements the security rule expression DSL: strict parsing
// and validation, deterministic JSON serialization and local evaluation
// against an instance inventory.
package rule

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/jsonstrict"
	"github.com/Masterminds/semver/v3"
)

// Expression limits enforced during parsing.
const (
	MaxDepth      = 32
	MaxNodes      = 256
	MaxModIDLen   = 128
	MaxLoaderType = 32
)

// Rule component names.
const (
	ComponentMinecraft = "minecraft"
	ComponentLoader    = "loader"
	ComponentMod       = "mod"
)

type exprKind string

const (
	kindAll       exprKind = "all"
	kindAny       exprKind = "any"
	kindNot       exprKind = "not"
	kindPredicate exprKind = "predicate"
)

// ValidationError is a structural or semantic validation error for a rule
// expression. Path is relative to the expression root, for example
// "all[0].predicate.version_range".
type ValidationError struct {
	Path    string
	Reason  string
	Message string
}

// Error implements the error interface.
func (e *ValidationError) Error() string {
	if e.Path == "" {
		return e.Message
	}
	return e.Path + ": " + e.Message
}

func newValidationError(path, reason, format string, args ...any) *ValidationError {
	return &ValidationError{Path: path, Reason: reason, Message: fmt.Sprintf(format, args...)}
}

func joinPath(base, child string) string {
	if base == "" {
		return child
	}
	return base + "." + child
}

// Predicate is a single leaf evaluated against an inventory component.
type Predicate struct {
	Component    string
	LoaderType   string
	ModID        string
	VersionRange string
	constraint   *semver.Constraints
}

type predicateWire struct {
	Component    string `json:"component"`
	LoaderType   string `json:"loader_type,omitempty"`
	ModID        string `json:"mod_id,omitempty"`
	VersionRange string `json:"version_range"`
}

// MarshalJSON encodes the predicate in the contract shape.
func (p *Predicate) MarshalJSON() ([]byte, error) {
	if p == nil {
		return []byte("null"), nil
	}
	return json.Marshal(predicateWire{
		Component:    p.Component,
		LoaderType:   p.LoaderType,
		ModID:        p.ModID,
		VersionRange: p.VersionRange,
	})
}

// Expr is a validated rule expression tree. Its JSON form matches the
// contract's RuleExpr schema: {"all":[...]}, {"any":[...]}, {"not":{...}} or
// {"predicate":{...}}.
type Expr struct {
	kind exprKind
	all  []Expr
	any  []Expr
	not  *Expr
	pred *Predicate
}

type allWire struct {
	All []Expr `json:"all"`
}

type anyWire struct {
	Any []Expr `json:"any"`
}

type notWire struct {
	Not *Expr `json:"not"`
}

type predicateWrapper struct {
	Predicate *Predicate `json:"predicate"`
}

// MarshalJSON encodes the expression in the contract shape.
func (e Expr) MarshalJSON() ([]byte, error) {
	switch e.kind {
	case kindAll:
		return json.Marshal(allWire{All: e.all})
	case kindAny:
		return json.Marshal(anyWire{Any: e.any})
	case kindNot:
		if e.not == nil {
			return nil, fmt.Errorf("rule: not expression is missing a child")
		}
		return json.Marshal(notWire{Not: e.not})
	case kindPredicate:
		if e.pred == nil {
			return nil, fmt.Errorf("rule: predicate expression is missing a predicate")
		}
		return json.Marshal(predicateWrapper{Predicate: e.pred})
	default:
		return nil, fmt.Errorf("rule: empty or invalid expression")
	}
}

// UnmarshalJSON parses and validates a RuleExpr.
func (e *Expr) UnmarshalJSON(data []byte) error {
	parsed, err := Parse(data)
	if err != nil {
		return err
	}
	*e = parsed
	return nil
}

// All returns the child expressions of an "all" expression.
func (e Expr) All() []Expr { return e.all }

// Any returns the child expressions of an "any" expression.
func (e Expr) Any() []Expr { return e.any }

// Not returns the child of a "not" expression.
func (e Expr) Not() *Expr { return e.not }

// Predicate returns the predicate of a leaf expression.
func (e Expr) Predicate() *Predicate { return e.pred }

// Kind returns the expression variant ("all", "any", "not" or "predicate").
func (e Expr) Kind() string { return string(e.kind) }

type parser struct {
	nodes int
}

// Parse strictly parses and validates a RuleExpr JSON document. It enforces
// the contract schema (no unknown fields, exactly one variant per object),
// non-empty all/any arrays, the predicate field rules, the version range
// grammar, a maximum nesting depth of MaxDepth and a maximum of MaxNodes
// expression nodes.
func Parse(data []byte) (Expr, error) {
	p := &parser{}
	expr, err := p.parseExpr(data, "", 1)
	if err != nil {
		return Expr{}, err
	}
	return expr, nil
}

func (p *parser) parseExpr(data []byte, path string, depth int) (Expr, error) {
	if depth > MaxDepth {
		return Expr{}, newValidationError(path, "depth_exceeded", "rule expression exceeds maximum depth of %d", MaxDepth)
	}
	p.nodes++
	if p.nodes > MaxNodes {
		return Expr{}, newValidationError(path, "too_many_nodes", "rule expression exceeds maximum of %d nodes", MaxNodes)
	}
	obj, err := jsonstrict.DecodeObject(data)
	if err != nil {
		reason := jsonstrict.Reason(err)
		switch reason {
		case "not_object":
			return Expr{}, newValidationError(path, "invalid_type", "rule expression must be a JSON object")
		case "duplicate_field":
			return Expr{}, newValidationError(path, "duplicate_field", "%s", err.Error())
		default:
			return Expr{}, newValidationError(path, "invalid_json", "%s", err.Error())
		}
	}
	for key := range obj {
		switch key {
		case "all", "any", "not", "predicate":
		default:
			return Expr{}, newValidationError(path, "unknown_field", "unknown field %q in rule expression", key)
		}
	}
	if len(obj) == 0 {
		return Expr{}, newValidationError(path, "missing_variant", "rule expression must contain exactly one of all, any, not or predicate")
	}
	if len(obj) > 1 {
		return Expr{}, newValidationError(path, "multiple_variants", "rule expression must contain exactly one of all, any, not or predicate")
	}
	switch {
	case obj["all"] != nil:
		children, err := p.parseChildren(obj["all"], joinPath(path, "all"), depth, "all")
		if err != nil {
			return Expr{}, err
		}
		return Expr{kind: kindAll, all: children}, nil
	case obj["any"] != nil:
		children, err := p.parseChildren(obj["any"], joinPath(path, "any"), depth, "any")
		if err != nil {
			return Expr{}, err
		}
		return Expr{kind: kindAny, any: children}, nil
	case obj["not"] != nil:
		child, err := p.parseExpr(obj["not"], joinPath(path, "not"), depth+1)
		if err != nil {
			return Expr{}, err
		}
		return Expr{kind: kindNot, not: &child}, nil
	default:
		pred, err := parsePredicate(obj["predicate"], joinPath(path, "predicate"))
		if err != nil {
			return Expr{}, err
		}
		return Expr{kind: kindPredicate, pred: pred}, nil
	}
}

func (p *parser) parseChildren(raw json.RawMessage, path string, depth int, name string) ([]Expr, error) {
	items, err := jsonstrict.DecodeArray(raw)
	if err != nil {
		return nil, newValidationError(path, "invalid_type", "%s must be an array of rule expressions", name)
	}
	if len(items) == 0 {
		return nil, newValidationError(path, "empty_expression", "%s must contain at least one expression", name)
	}
	if len(items) > MaxNodes {
		return nil, newValidationError(path, "too_many_nodes", "rule expression exceeds maximum of %d nodes", MaxNodes)
	}
	children := make([]Expr, 0, len(items))
	for i, item := range items {
		child, err := p.parseExpr(item, fmt.Sprintf("%s[%d]", path, i), depth+1)
		if err != nil {
			return nil, err
		}
		children = append(children, child)
	}
	return children, nil
}

var modIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

var allowedLoaderTypes = map[string]struct{}{
	"fabric":     {},
	"forge":      {},
	"neoforge":   {},
	"quilt":      {},
	"liteloader": {},
	"rift":       {},
}

// IsAllowedLoaderType reports whether s is a supported loader type.
func IsAllowedLoaderType(s string) bool {
	_, ok := allowedLoaderTypes[s]
	return ok
}

// IsValidModID reports whether s matches the contract mod_id pattern
// ^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$.
func IsValidModID(s string) bool {
	return modIDPattern.MatchString(s)
}

// IsValidComponent reports whether s is a known rule component.
func IsValidComponent(s string) bool {
	switch s {
	case ComponentMinecraft, ComponentLoader, ComponentMod:
		return true
	default:
		return false
	}
}

func parsePredicate(raw json.RawMessage, path string) (*Predicate, error) {
	obj, err := jsonstrict.DecodeObject(raw)
	if err != nil {
		reason := jsonstrict.Reason(err)
		switch reason {
		case "not_object":
			return nil, newValidationError(path, "invalid_type", "predicate must be a JSON object")
		case "duplicate_field":
			return nil, newValidationError(path, "duplicate_field", "%s", err.Error())
		default:
			return nil, newValidationError(path, "invalid_json", "%s", err.Error())
		}
	}
	for key := range obj {
		switch key {
		case "component", "loader_type", "mod_id", "version_range":
		default:
			return nil, newValidationError(path, "unknown_field", "unknown field %q in predicate", key)
		}
	}
	componentRaw, ok := obj["component"]
	if !ok {
		return nil, newValidationError(joinPath(path, "component"), "missing_field", "predicate.component is required")
	}
	if jsonstrict.IsNull(componentRaw) {
		return nil, newValidationError(joinPath(path, "component"), "invalid_type", "predicate.component must be a string")
	}
	component, err := jsonstrict.DecodeString(componentRaw)
	if err != nil {
		return nil, newValidationError(joinPath(path, "component"), "invalid_type", "predicate.component must be a string")
	}
	if !IsValidComponent(component) {
		return nil, newValidationError(joinPath(path, "component"), "invalid_component", "component must be one of minecraft, loader or mod")
	}
	rangeRaw, ok := obj["version_range"]
	if !ok {
		return nil, newValidationError(joinPath(path, "version_range"), "missing_field", "predicate.version_range is required")
	}
	if jsonstrict.IsNull(rangeRaw) {
		return nil, newValidationError(joinPath(path, "version_range"), "invalid_type", "predicate.version_range must be a string")
	}
	rangeText, err := jsonstrict.DecodeString(rangeRaw)
	if err != nil {
		return nil, newValidationError(joinPath(path, "version_range"), "invalid_type", "predicate.version_range must be a string")
	}
	rangeText = strings.TrimSpace(rangeText)
	if utf8.RuneCountInString(rangeText) > MaxVersionRangeLen {
		return nil, newValidationError(joinPath(path, "version_range"), "invalid_version_range", "version_range exceeds %d characters", MaxVersionRangeLen)
	}
	for _, field := range []string{"loader_type", "mod_id"} {
		if rawField, present := obj[field]; present && jsonstrict.IsNull(rawField) {
			return nil, newValidationError(joinPath(path, field), "invalid_type", "predicate.%s must be a string", field)
		}
	}

	pred := &Predicate{Component: component, VersionRange: rangeText}
	switch component {
	case ComponentMinecraft:
		if _, present := obj["loader_type"]; present {
			return nil, newValidationError(joinPath(path, "loader_type"), "unexpected_field", "loader_type is only allowed when component is loader")
		}
		if _, present := obj["mod_id"]; present {
			return nil, newValidationError(joinPath(path, "mod_id"), "unexpected_field", "mod_id is only allowed when component is mod")
		}
	case ComponentLoader:
		if _, present := obj["mod_id"]; present {
			return nil, newValidationError(joinPath(path, "mod_id"), "unexpected_field", "mod_id is only allowed when component is mod")
		}
		loaderRaw, ok := obj["loader_type"]
		if !ok {
			return nil, newValidationError(joinPath(path, "loader_type"), "missing_field", "loader_type is required when component is loader")
		}
		loaderType, err := jsonstrict.DecodeString(loaderRaw)
		if err != nil {
			return nil, newValidationError(joinPath(path, "loader_type"), "invalid_type", "loader_type must be a string")
		}
		if loaderType == "" || utf8.RuneCountInString(loaderType) > MaxLoaderType || !IsAllowedLoaderType(loaderType) {
			return nil, newValidationError(joinPath(path, "loader_type"), "invalid_loader_type", "loader_type must be one of fabric, forge, neoforge, quilt, liteloader or rift")
		}
		pred.LoaderType = loaderType
	case ComponentMod:
		if _, present := obj["loader_type"]; present {
			return nil, newValidationError(joinPath(path, "loader_type"), "unexpected_field", "loader_type is only allowed when component is loader")
		}
		modRaw, ok := obj["mod_id"]
		if !ok {
			return nil, newValidationError(joinPath(path, "mod_id"), "missing_field", "mod_id is required when component is mod")
		}
		modID, err := jsonstrict.DecodeString(modRaw)
		if err != nil {
			return nil, newValidationError(joinPath(path, "mod_id"), "invalid_type", "mod_id must be a string")
		}
		if !IsValidModID(modID) {
			return nil, newValidationError(joinPath(path, "mod_id"), "invalid_mod_id", "mod_id must match ^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$")
		}
		pred.ModID = modID
	}
	constraint, err := ParseVersionRange(rangeText)
	if err != nil {
		return nil, newValidationError(joinPath(path, "version_range"), "invalid_version_range", "%s", err.Error())
	}
	pred.constraint = constraint
	return pred, nil
}

// Inventory is the local instance inventory evaluated by rules.
type Inventory struct {
	Minecraft     string
	HasLoader     bool
	LoaderType    string
	LoaderVersion string
	Mods          []Mod
}

// Mod is an installed mod and its version.
type Mod struct {
	ID      string
	Version string
}

// Eval evaluates the expression against an inventory. Components whose
// version is not strict SemVer 2.0.0 never satisfy a version range.
func (e Expr) Eval(inv Inventory) bool {
	switch e.kind {
	case kindAll:
		for i := range e.all {
			if !e.all[i].Eval(inv) {
				return false
			}
		}
		return true
	case kindAny:
		for i := range e.any {
			if e.any[i].Eval(inv) {
				return true
			}
		}
		return false
	case kindNot:
		if e.not == nil {
			return false
		}
		return !e.not.Eval(inv)
	case kindPredicate:
		if e.pred == nil || e.pred.constraint == nil {
			return false
		}
		return e.pred.eval(inv)
	default:
		return false
	}
}

func (p *Predicate) eval(inv Inventory) bool {
	switch p.Component {
	case ComponentMinecraft:
		version, ok := parseInventoryVersion(inv.Minecraft)
		if !ok {
			return false
		}
		return p.constraint.Check(version)
	case ComponentLoader:
		if !inv.HasLoader {
			return false
		}
		if !strings.EqualFold(inv.LoaderType, p.LoaderType) {
			return false
		}
		version, ok := parseInventoryVersion(inv.LoaderVersion)
		if !ok {
			return false
		}
		return p.constraint.Check(version)
	case ComponentMod:
		for _, mod := range inv.Mods {
			if !strings.EqualFold(mod.ID, p.ModID) {
				continue
			}
			version, ok := parseInventoryVersion(mod.Version)
			if !ok {
				continue
			}
			if p.constraint.Check(version) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func parseInventoryVersion(raw string) (*semver.Version, bool) {
	version, err := semver.StrictNewVersion(raw)
	if err != nil {
		return nil, false
	}
	return version, true
}

// Validate runs structural validation on an already constructed expression.
// It is mainly useful for tests of the JSON parse path; use Parse for input.
func (e Expr) Validate() error {
	switch e.kind {
	case kindAll:
		if len(e.all) == 0 {
			return newValidationError("all", "empty_expression", "all must contain at least one expression")
		}
		for _, child := range e.all {
			if err := child.Validate(); err != nil {
				return err
			}
		}
		return nil
	case kindAny:
		if len(e.any) == 0 {
			return newValidationError("any", "empty_expression", "any must contain at least one expression")
		}
		for _, child := range e.any {
			if err := child.Validate(); err != nil {
				return err
			}
		}
		return nil
	case kindNot:
		if e.not == nil {
			return newValidationError("not", "missing_field", "not requires a child expression")
		}
		return e.not.Validate()
	case kindPredicate:
		if e.pred == nil {
			return newValidationError("predicate", "missing_field", "predicate is required")
		}
		if e.pred.constraint == nil {
			if _, err := ParseVersionRange(e.pred.VersionRange); err != nil {
				return newValidationError("predicate.version_range", "invalid_version_range", "%s", err.Error())
			}
		}
		return nil
	default:
		return newValidationError("", "missing_variant", "rule expression is empty")
	}
}
