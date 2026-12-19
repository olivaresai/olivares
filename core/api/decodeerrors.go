// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type requestBodyFieldError struct {
	message string
	cause   error
}

func (e *requestBodyFieldError) Error() string { return e.message }
func (e *requestBodyFieldError) Unwrap() error { return e.cause }

// RequestBodyErrorMessage adds only the safe field diagnostic classified by
// DecodeRequestBody. Other failures retain the route's existing wording; raw
// decoder errors can contain Go type names, custom unmarshaler data or I/O details.
func RequestBodyErrorMessage(err error, fallback string) string {
	var field *requestBodyFieldError
	if errors.As(err, &field) {
		return fallback + ": " + field.message
	}
	return fallback
}

func classifyRequestBodyError(err error, body []byte, v any) error {
	diagnostic := json.NewDecoder(bytes.NewReader(body))
	diagnostic.UseNumber()
	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &mismatch) {
		// Custom decoders may return offsets relative to only their own value.
		// Inspect type metadata, never execute a decoder again or render Field.
		if _, direct := err.(*json.UnmarshalTypeError); !direct ||
			requestBodyUsesCustomDecoder(reflect.TypeOf(v), mismatch.Field) ||
			(mismatch.Field == "" && mismatchFromNestedCustomDecoder(reflect.TypeOf(v), mismatch, body)) {
			return err
		}
		path := jsonErrorPath(diagnostic, nil, "", "", mismatch.Offset)
		if path == "" {
			path = "$"
		}
		return &requestBodyFieldError{message: "invalid value for field " + quotedJSONPath(path), cause: err}
	}
	// encoding/json has no exported unknown-field error type. Match its exact
	// prefix and unquote the field, rather than sending the raw error to clients.
	if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		if name, parseErr := strconv.Unquote(field); parseErr == nil {
			path := jsonErrorPath(diagnostic, reflect.TypeOf(v), "", name, 0)
			if path == "" {
				path = name
			}
			return &requestBodyFieldError{message: "unknown field " + quotedJSONPath(path), cause: err}
		}
	}
	return err
}

// Field is used only to detect custom decoders whose offsets are unreliable.
// Its components can include JSON names, promoted Go names, slice/array
// indices, and map keys.
func requestBodyUsesCustomDecoder(typ reflect.Type, field string) bool {
	field = strings.TrimPrefix(field, ".")
	var nonShortening map[reflect.Type]bool
	for {
		seen := make(map[reflect.Type]bool)
		for typ != nil && typ.Kind() == reflect.Pointer {
			if implementsCustomUnmarshaler(typ) {
				return true
			}
			if seen[typ] {
				return false // A pointer cycle has no custom leaf decoder.
			}
			seen[typ] = true
			typ = typ.Elem()
		}
		if typ == nil {
			return true
		}
		if implementsCustomUnmarshaler(typ) {
			return true
		}
		if field == "" {
			return containerLeafUsesCustomDecoder(typ)
		}
		switch typ.Kind() {
		case reflect.Array, reflect.Slice:
			// Go 1.27 encoding/json includes array/slice indices in
			// UnmarshalTypeError.Field (e.g. "items.1.id").
			seg, rest, _ := strings.Cut(field, ".")
			if isDecimalIndex(seg) {
				field = rest
				nonShortening = nil
			} else {
				if nonShortening == nil {
					nonShortening = make(map[reflect.Type]bool)
				}
				if nonShortening[typ] {
					return true
				}
				nonShortening[typ] = true
			}
			typ = typ.Elem()
		case reflect.Map:
			// Go 1.27 encoding/json includes map keys in UnmarshalTypeError.Field
			// (e.g. "request.id" or "request.bad").
			if implementsCustomUnmarshaler(typ.Key()) {
				return true
			}
			elem := derefType(typ.Elem())
			if elem != nil && elem.Kind() != reflect.Struct && elem.Kind() != reflect.Map && elem.Kind() != reflect.Slice && elem.Kind() != reflect.Array && elem.Kind() != reflect.Interface {
				return implementsCustomUnmarshaler(typ.Elem())
			}
			_, rest, _ := strings.Cut(field, ".")
			field = rest
			nonShortening = nil
			typ = typ.Elem()
		case reflect.Struct:
			// A JSON tag may itself contain dots.
			if child := jsonFieldType(typ, field); child != nil {
				typ, field = child, ""
				nonShortening = nil
				continue
			}
			key, remaining, _ := strings.Cut(field, ".")
			child := jsonFieldType(typ, key)
			if child == nil {
				f, ok := typ.FieldByName(key)
				if !ok {
					return true
				}
				child = f.Type
			}
			typ, field = child, remaining
			nonShortening = nil
		default:
			return true
		}
	}
}

func implementsCustomUnmarshaler(typ reflect.Type) bool {
	if typ == nil {
		return false
	}
	unmarshaler := reflect.TypeFor[json.Unmarshaler]()
	if typ.Implements(unmarshaler) || reflect.PointerTo(typ).Implements(unmarshaler) {
		return true
	}
	textUnmarshaler := reflect.TypeFor[encoding.TextUnmarshaler]()
	return typ.Implements(textUnmarshaler) || reflect.PointerTo(typ).Implements(textUnmarshaler)
}

func derefType(typ reflect.Type) reflect.Type {
	seen := make(map[reflect.Type]bool)
	for typ != nil && typ.Kind() == reflect.Pointer {
		if seen[typ] {
			return nil
		}
		seen[typ] = true
		typ = typ.Elem()
	}
	return typ
}

func isDecimalIndex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func containerLeafUsesCustomDecoder(typ reflect.Type) bool {
	seen := make(map[reflect.Type]bool)
	for typ != nil {
		if implementsCustomUnmarshaler(typ) {
			return true
		}
		switch typ.Kind() {
		case reflect.Pointer, reflect.Array, reflect.Slice:
			if seen[typ] {
				return false // A container cycle has no custom leaf decoder.
			}
			seen[typ] = true
			typ = typ.Elem()
		case reflect.Map:
			if implementsCustomUnmarshaler(typ.Key()) {
				return true
			}
			if seen[typ] {
				return false // A container cycle has no custom leaf decoder.
			}
			seen[typ] = true
			typ = typ.Elem()
		default:
			return false
		}
	}
	return true
}

func typeContainsCustomDecoder(typ reflect.Type) bool {
	seen := make(map[reflect.Type]bool)
	var walk func(reflect.Type) bool
	walk = func(t reflect.Type) bool {
		if t == nil {
			return false
		}
		if implementsCustomUnmarshaler(t) {
			return true
		}
		if seen[t] {
			return false
		}
		seen[t] = true
		switch t.Kind() {
		case reflect.Pointer, reflect.Array, reflect.Slice:
			return walk(t.Elem())
		case reflect.Map:
			return walk(t.Key()) || walk(t.Elem())
		case reflect.Struct:
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				if f.PkgPath != "" && !f.Anonymous {
					continue
				}
				if f.Tag.Get("json") == "-" {
					continue
				}
				if walk(f.Type) {
					return true
				}
			}
		}
		return false
	}
	return walk(typ)
}

// mismatchFromNestedCustomDecoder guards against Go 1.27 returning an inner
// custom UnmarshalJSON's *json.UnmarshalTypeError verbatim with Field == ""
// and a relative Offset that would otherwise point into an earlier sibling.
func mismatchFromNestedCustomDecoder(rootType reflect.Type, mismatch *json.UnmarshalTypeError, body []byte) bool {
	root := derefType(rootType)
	if root == nil {
		return true
	}
	if !typeContainsCustomDecoder(root) {
		return false
	}
	if mismatch.Type != root {
		return true
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 {
		switch root.Kind() {
		case reflect.Struct, reflect.Map:
			if trimmed[0] == '{' {
				return true
			}
		case reflect.Slice, reflect.Array:
			if trimmed[0] == '[' {
				return true
			}
		}
	}
	return false
}

// Bound diagnostics as well as the body. Quoting keeps control characters out
// of messages and never includes the value supplied for a field.
func quotedJSONPath(path string) string {
	const limit = 256
	if len(path) > limit {
		path = path[:limit] + "…"
	}
	return strconv.QuoteToASCII(path)
}

// Locate type failures by byte offset, never UnmarshalTypeError.Field: that
// property can include Go names for promoted fields. Unknown-field errors have
// only a leaf name, so follow the destination's JSON fields on that error path.
// Validation remains the standard decoder's job; this walk is diagnostics only.
func jsonErrorPath(dec *json.Decoder, typ reflect.Type, path, name string, offset int64) string {
	if len(path) > 256 {
		var skip json.RawMessage
		_ = dec.Decode(&skip)
		return ""
	}
	for typ != nil && typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if offset == 0 {
		if typ != nil && reflect.PointerTo(typ).Implements(reflect.TypeFor[json.Unmarshaler]()) {
			// Do not infer a custom value's fields. Consume it so later siblings
			// can still identify the standard decoder's unknown field.
			var skip json.RawMessage
			_ = dec.Decode(&skip)
			return ""
		}
		if typ == nil || typ.Kind() == reflect.Interface {
			var skip json.RawMessage
			_ = dec.Decode(&skip)
			return ""
		}
	}
	before := dec.InputOffset()
	token, err := dec.Token()
	if err != nil {
		return ""
	}
	if offset > before && offset <= dec.InputOffset() {
		if path == "" {
			return "$"
		}
		return path
	}
	switch token {
	case json.Delim('{'):
		for dec.More() {
			before := dec.InputOffset()
			token, err := dec.Token()
			if err != nil {
				return ""
			}
			key, ok := token.(string)
			if !ok {
				return ""
			}
			childPath := jsonMemberPath(path, key)
			// A typed map may reject the member name itself (e.g. a nonnumeric key).
			if offset > before && offset <= dec.InputOffset() {
				return childPath
			}
			var childType reflect.Type
			if typ != nil {
				switch typ.Kind() {
				case reflect.Struct:
					childType = jsonFieldType(typ, key)
					if key == name && childType == nil {
						return childPath
					}
				case reflect.Map:
					childType = typ.Elem()
				}
			}
			if found := jsonErrorPath(dec, childType, childPath, name, offset); found != "" {
				return found
			}
		}
		_, _ = dec.Token()
	case json.Delim('['):
		for i := 0; dec.More(); i++ {
			var childType reflect.Type
			if typ != nil && (typ.Kind() == reflect.Array || typ.Kind() == reflect.Slice) {
				childType = typ.Elem()
			}
			if found := jsonErrorPath(dec, childType, fmt.Sprintf("%s[%d]", path, i), name, offset); found != "" {
				return found
			}
		}
		_, _ = dec.Token()
	}
	return ""
}

func jsonMemberPath(parent, name string) string {
	for i, c := range name {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '_' && (i <= 0 || c < '0' || c > '9') {
			return parent + "[" + strconv.QuoteToASCII(name) + "]"
		}
	}
	if name == "" {
		return parent + `[""]`
	}
	if parent == "" {
		return name
	}
	return parent + "." + name
}

// Resolve JSON names rather than Go names: encoding/json promotes anonymous
// structs, selects the shallowest field, and favors a tagged field at equal
// depth. Conflicting fields at the same priority are not accepted by it.
func jsonFieldType(typ reflect.Type, key string) reflect.Type {
	type candidate struct {
		typ               reflect.Type
		depth, order      int
		tagged, ambiguous bool
	}
	fields := make(map[string]candidate)
	active := make(map[reflect.Type]bool)
	order := 0
	var walk func(reflect.Type, int)
	walk = func(t reflect.Type, depth int) {
		if active[t] {
			return
		}
		active[t] = true
		defer delete(active, t)
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			underlying := f.Type
			for underlying.Kind() == reflect.Pointer {
				underlying = underlying.Elem()
			}
			if f.PkgPath != "" && (!f.Anonymous || underlying.Kind() != reflect.Struct) {
				continue
			}
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name := parseJSONTagName(tag)
			if name == "" && f.Anonymous && underlying.Kind() == reflect.Struct {
				walk(underlying, depth+1)
				continue
			}
			tagged := name != ""
			if name == "" {
				name = f.Name
			}
			order++
			next := candidate{typ: f.Type, depth: depth, order: order, tagged: tagged}
			previous, exists := fields[name]
			switch {
			case !exists || depth < previous.depth || depth == previous.depth && tagged && !previous.tagged:
				fields[name] = next
			case depth == previous.depth && tagged == previous.tagged:
				previous.ambiguous = true
				fields[name] = previous
			}
		}
	}
	walk(typ, 0)
	if exact, ok := fields[key]; ok {
		if exact.ambiguous {
			return nil
		}
		return exact.typ
	}
	var folded candidate
	for name, f := range fields {
		if !f.ambiguous && strings.EqualFold(name, key) && (folded.typ == nil || f.order < folded.order) {
			folded = f
		}
	}
	return folded.typ
}

// parseJSONTagName mirrors Go 1.27 encoding/json's tag name extraction
// (encoding/json/v2/fields.go parseFieldOptions): an unescaped name stops at
// the first comma or reserved character (\, ', ", `). When a reserved character
// precedes the comma (or end of tag), encoding/json keeps a leading Go
// identifier prefix if present, otherwise falls back to the Go struct field name.
func parseJSONTagName(tag string) string {
	if tag == "" || strings.HasPrefix(tag, ",") {
		return ""
	}
	n := len(tag) - len(strings.TrimLeftFunc(tag, func(r rune) bool {
		return !strings.ContainsRune(",\\'\"`", r)
	}))
	name := tag[:n]
	if !strings.HasPrefix(tag[n:], ",") && len(name) != len(tag) {
		r, _ := utf8.DecodeRuneInString(tag)
		if r != '_' && !unicode.IsLetter(r) {
			return ""
		}
		idLen := len(tag) - len(strings.TrimLeftFunc(tag, func(r rune) bool {
			return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
		}))
		name = tag[:idLen]
	}
	if !utf8.ValidString(name) {
		name = string([]rune(name))
	}
	return name
}
