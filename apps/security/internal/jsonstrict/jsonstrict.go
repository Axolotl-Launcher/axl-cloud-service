// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package jsonstrict contains strict JSON decoding helpers shared by the
// security service's rule parser and HTTP validation layer.
package jsonstrict

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Error is a typed strict-decoding error with a machine-readable Reason.
type Error struct {
	Reason  string
	Message string
}

// Error implements the error interface.
func (e *Error) Error() string { return e.Message }

// DecodeObject parses data as a single JSON object with string keys. It
// rejects duplicate keys, non-object top-level values and trailing data.
func DecodeObject(data []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, &Error{Reason: "invalid_json", Message: fmt.Sprintf("invalid JSON object: %v", err)}
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, &Error{Reason: "not_object", Message: "value must be a JSON object"}
	}
	out := make(map[string]json.RawMessage)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, &Error{Reason: "invalid_json", Message: fmt.Sprintf("invalid JSON object key: %v", err)}
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, &Error{Reason: "invalid_json", Message: "object key must be a string"}
		}
		if _, dup := out[key]; dup {
			return nil, &Error{Reason: "duplicate_field", Message: fmt.Sprintf("duplicate field %q", key)}
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, &Error{Reason: "invalid_json", Message: fmt.Sprintf("invalid value for field %q: %v", key, err)}
		}
		out[key] = raw
	}
	if _, err := dec.Token(); err != nil {
		return nil, &Error{Reason: "invalid_json", Message: fmt.Sprintf("invalid JSON object: %v", err)}
	}
	if tok, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, &Error{Reason: "invalid_json", Message: fmt.Sprintf("trailing data after JSON value: %v", err)}
		}
		return nil, &Error{Reason: "trailing_data", Message: fmt.Sprintf("unexpected trailing token %v", tok)}
	}
	return out, nil
}

// IsNull reports whether raw is the JSON literal null (ignoring whitespace).
func IsNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// DecodeString decodes raw as a JSON string, rejecting null and non-strings.
func DecodeString(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '"' {
		return "", &Error{Reason: "invalid_type", Message: "value must be a string"}
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", &Error{Reason: "invalid_type", Message: "value must be a string"}
	}
	return s, nil
}

// IsArray reports whether raw starts with a JSON array delimiter.
func IsArray(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '['
}

// DecodeArray decodes raw as a JSON array of raw elements, rejecting null and
// non-arrays.
func DecodeArray(raw json.RawMessage) ([]json.RawMessage, error) {
	if !IsArray(raw) {
		return nil, &Error{Reason: "invalid_type", Message: "value must be an array"}
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, &Error{Reason: "invalid_json", Message: fmt.Sprintf("invalid JSON array: %v", err)}
	}
	return items, nil
}

// Reason returns the machine-readable reason of a strict decoding error, or
// "invalid_json" for errors from other packages.
func Reason(err error) string {
	var strictErr *Error
	if errors.As(err, &strictErr) && strictErr.Reason != "" {
		return strictErr.Reason
	}
	return "invalid_json"
}
