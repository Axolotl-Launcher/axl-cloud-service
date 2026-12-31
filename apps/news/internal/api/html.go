// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"html"
	"net/url"
	"strings"
)

// UnsafeHTMLError describes why article body_html was rejected. Handlers map
// it to a 400 unsafe_html error envelope.
type UnsafeHTMLError struct {
	Reason string
}

func (e *UnsafeHTMLError) Error() string {
	return "unsafe HTML: " + e.Reason
}

// allowedHTMLTags is the set of tags accepted in sanitized translator output.
// It covers the normal article vocabulary described by the wire contract and
// the upstream Project-Sundial body extraction rules.
var allowedHTMLTags = map[string]struct{}{
	"p": {}, "h1": {}, "h2": {}, "h3": {}, "h4": {}, "h5": {}, "h6": {},
	"ul": {}, "ol": {}, "li": {},
	"a": {}, "img": {},
	"blockquote": {}, "pre": {}, "code": {},
	"strong": {}, "em": {}, "b": {}, "i": {}, "u": {}, "s": {},
	"sup": {}, "sub": {}, "br": {}, "hr": {},
	"figure": {}, "figcaption": {},
	"table": {}, "caption": {}, "thead": {}, "tbody": {}, "tfoot": {}, "tr": {}, "td": {}, "th": {},
	"div": {}, "span": {}, "picture": {}, "source": {}, "iframe": {},
}

// disallowedURLAttributes carry URLs that are not validated individually and
// therefore must not appear in translated article HTML.
var disallowedURLAttributes = map[string]struct{}{
	"srcset": {}, "srcdoc": {}, "formaction": {}, "action": {},
	"poster": {}, "background": {}, "dynsrc": {}, "lowsrc": {},
	"xlink:href": {},
}

// ValidateBodyHTML rejects unsafe or unsupported markup in body_html. It
// enforces an allowlist of article tags, rejects event-handler attributes
// (on*=), rejects javascript:/data:/vbscript: URLs in any attribute value and
// requires http(s) URLs for href and src attributes.
func ValidateBodyHTML(body string) error {
	if strings.TrimSpace(body) == "" {
		return &UnsafeHTMLError{Reason: "body_html must not be empty"}
	}
	i := 0
	for i < len(body) {
		lt := strings.IndexByte(body[i:], '<')
		if lt < 0 {
			break
		}
		i += lt
		if strings.HasPrefix(body[i:], "<!--") {
			end := strings.Index(body[i+4:], "-->")
			if end < 0 {
				return &UnsafeHTMLError{Reason: "unterminated HTML comment"}
			}
			i += 4 + end + 3
			continue
		}
		if strings.HasPrefix(body[i:], "<!") || strings.HasPrefix(body[i:], "<?") {
			gt := strings.IndexByte(body[i:], '>')
			if gt < 0 {
				return &UnsafeHTMLError{Reason: "unterminated HTML declaration"}
			}
			i += gt + 1
			continue
		}
		j := i + 1
		closing := false
		if j < len(body) && body[j] == '/' {
			closing = true
			j++
		}
		if j >= len(body) || !isASCIILetter(body[j]) {
			// A literal '<' in text that does not start a tag.
			i++
			continue
		}
		nameStart := j
		for j < len(body) && isTagNameChar(body[j]) {
			j++
		}
		name := strings.ToLower(body[nameStart:j])
		if _, ok := allowedHTMLTags[name]; !ok {
			return &UnsafeHTMLError{Reason: "disallowed <" + name + "> element"}
		}
		tagEnd, err := findTagEnd(body, j)
		if err != nil {
			return err
		}
		if closing {
			if strings.TrimSpace(body[j:tagEnd]) != "" {
				return &UnsafeHTMLError{Reason: "malformed closing </" + name + "> tag"}
			}
			i = tagEnd + 1
			continue
		}
		if err := validateTagAttributes(name, body[j:tagEnd]); err != nil {
			return err
		}
		i = tagEnd + 1
	}
	return nil
}

func findTagEnd(body string, start int) (int, error) {
	var quote byte
	for k := start; k < len(body); k++ {
		ch := body[k]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '>':
			return k, nil
		}
	}
	return 0, &UnsafeHTMLError{Reason: "unterminated HTML tag"}
}

func validateTagAttributes(tag, raw string) error {
	i := 0
	for i < len(raw) {
		for i < len(raw) && (isHTMLSpace(raw[i]) || raw[i] == '/') {
			i++
		}
		if i >= len(raw) {
			break
		}
		nameStart := i
		for i < len(raw) && !isHTMLSpace(raw[i]) && raw[i] != '=' && raw[i] != '/' {
			i++
		}
		attrName := strings.ToLower(raw[nameStart:i])
		if attrName == "" {
			i++
			continue
		}
		// Skip whitespace between the attribute name and '='.
		for i < len(raw) && isHTMLSpace(raw[i]) {
			i++
		}
		var value string
		hasValue := false
		if i < len(raw) && raw[i] == '=' {
			hasValue = true
			i++
			for i < len(raw) && isHTMLSpace(raw[i]) {
				i++
			}
			if i < len(raw) && (raw[i] == '"' || raw[i] == '\'') {
				quote := raw[i]
				i++
				valueStart := i
				for i < len(raw) && raw[i] != quote {
					i++
				}
				if i >= len(raw) {
					return &UnsafeHTMLError{Reason: "unterminated attribute value in <" + tag + ">"}
				}
				value = raw[valueStart:i]
				i++
			} else {
				valueStart := i
				for i < len(raw) && !isHTMLSpace(raw[i]) {
					i++
				}
				value = raw[valueStart:i]
			}
		}

		if isEventAttribute(attrName) {
			return &UnsafeHTMLError{Reason: "event handler attribute " + attrName + " is not allowed"}
		}
		if _, bad := disallowedURLAttributes[attrName]; bad {
			return &UnsafeHTMLError{Reason: "attribute " + attrName + " is not allowed"}
		}
		if !hasValue {
			if attrName == "href" || attrName == "src" {
				return &UnsafeHTMLError{Reason: "attribute " + attrName + " requires an http(s) URL"}
			}
			continue
		}
		if err := validateAttributeValue(tag, attrName, value); err != nil {
			return err
		}
	}
	return nil
}

func validateAttributeValue(tag, attrName, value string) error {
	normalized := normalizeForSchemeCheck(value)
	for _, scheme := range []string{"javascript:", "data:", "vbscript:"} {
		if strings.Contains(normalized, scheme) {
			return &UnsafeHTMLError{Reason: "disallowed URL scheme in attribute " + attrName}
		}
	}
	switch attrName {
	case "href", "src":
		decoded := strings.TrimSpace(html.UnescapeString(value))
		parsed, err := url.Parse(decoded)
		if err != nil {
			return &UnsafeHTMLError{Reason: "invalid URL in attribute " + attrName}
		}
		scheme := strings.ToLower(parsed.Scheme)
		if (scheme != "http" && scheme != "https") || parsed.Host == "" {
			return &UnsafeHTMLError{Reason: "attribute " + attrName + " on <" + tag + "> must be an absolute http(s) URL"}
		}
		if tag == "iframe" && scheme != "https" {
			return &UnsafeHTMLError{Reason: "attribute " + attrName + " on <iframe> must use https"}
		}
	}
	return nil
}

// normalizeForSchemeCheck lowercases value, decodes HTML entities and strips
// ASCII whitespace and control characters so obfuscated schemes such as
// "java&#x09;script:" or "java\tscript:" are still detected.
func normalizeForSchemeCheck(value string) string {
	decoded := strings.ToLower(html.UnescapeString(value))
	var b strings.Builder
	b.Grow(len(decoded))
	for i := 0; i < len(decoded); i++ {
		ch := decoded[i]
		if ch <= 0x20 || ch == 0x7f {
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func isEventAttribute(name string) bool {
	if len(name) <= 2 || !strings.HasPrefix(name, "on") {
		return false
	}
	for i := 2; i < len(name); i++ {
		if !isASCIILetter(name[i]) {
			return false
		}
	}
	return true
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isTagNameChar(b byte) bool {
	return isASCIILetter(b) || (b >= '0' && b <= '9') || b == '-'
}

func isHTMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}
