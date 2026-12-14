// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package jsoncontract judges the -o json of one command answered by two binaries, by the contract AGENTS.md states
// for JSON: nothing a script reads goes away, changes its name or its type, or answers another value on the same host.
// What the contract allows passes and is named: a field, a check or a list entry the new binary adds, and an order
// that changed where no script reads one (an object's keys, or the entries of a list matched by name). It is never
// weaker than the comparison of bytes it replaces on what a script reads: one document stays one, a list named by a
// field keeps one entry per name, and a list of plain values keeps its order. That comparison turned main red once at
// every added doctor check (the selinux-confinement check of 2026-12-09, the only difference that run had).
package jsoncontract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// Change is one difference between the two answers. Breaks says whether the contract refuses it.
type Change struct {
	kind   string // added, reordered: allowed; removed, renamed, retyped, changed: a break
	path   string
	detail string
}

func (c Change) Breaks() bool { return c.kind != "added" && c.kind != "reordered" }

func (c Change) String() string {
	path := c.path
	if path == "" {
		path = "(the whole answer)"
	}
	if c.detail == "" {
		return c.kind + " " + path
	}
	return c.kind + " " + path + ": " + c.detail
}

// jsonValue is a decoded JSON value that keeps the order of an object's keys and the literal text of a scalar.
type jsonValue struct {
	kind   string // object, array, string, number, bool, null
	keys   []string
	fields map[string]*jsonValue
	items  []*jsonValue
	text   string
}

func decodeJSONValue(dec *json.Decoder) (*jsonValue, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch v := tok.(type) {
	case json.Delim:
		switch v {
		case '{':
			obj := &jsonValue{kind: "object", fields: map[string]*jsonValue{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kt.(string)
				if !ok {
					return nil, fmt.Errorf("an object key that is not a string: %v", kt)
				}
				val, err := decodeJSONValue(dec)
				if err != nil {
					return nil, err
				}
				if _, dup := obj.fields[key]; dup {
					return nil, fmt.Errorf("the key %q twice in one object", key)
				}
				obj.keys = append(obj.keys, key)
				obj.fields[key] = val
			}
			_, err := dec.Token() // }
			return obj, err
		case '[':
			arr := &jsonValue{kind: "array"}
			for dec.More() {
				val, err := decodeJSONValue(dec)
				if err != nil {
					return nil, err
				}
				arr.items = append(arr.items, val)
			}
			_, err := dec.Token() // ]
			return arr, err
		}
		return nil, fmt.Errorf("unexpected %v", v)
	case string:
		return &jsonValue{kind: "string", text: v}, nil
	case json.Number:
		return &jsonValue{kind: "number", text: v.String()}, nil
	case bool:
		return &jsonValue{kind: "bool", text: strconv.FormatBool(v)}, nil
	case nil:
		return &jsonValue{kind: "null", text: "null"}, nil
	}
	return nil, fmt.Errorf("unexpected token %v", tok)
}

// decodeJSONAnswer reads every JSON document of a command's standard output, in order.
func decodeJSONAnswer(out []byte) ([]*jsonValue, error) {
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	var docs []*jsonValue
	for dec.More() {
		doc, err := decodeJSONValue(dec)
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF // the input ended inside a document
		}
		if err != nil {
			return nil, err
		}
		docs = append(docs, doc)
	}
	// Only the end of the input may follow the last document.
	if tok, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("after the last document: %v %v", tok, err)
	}
	return docs, nil
}

// canonicalJSON is a value's text with every object's keys sorted: two values are the same when it is.
func canonicalJSON(v *jsonValue) string {
	var b strings.Builder
	var walk func(*jsonValue)
	walk = func(v *jsonValue) {
		switch v.kind {
		case "object":
			keys := append([]string(nil), v.keys...)
			sort.Strings(keys)
			b.WriteByte('{')
			for i, k := range keys {
				if i > 0 {
					b.WriteByte(',')
				}
				b.WriteString(strconv.Quote(k) + ":")
				walk(v.fields[k])
			}
			b.WriteByte('}')
		case "array":
			b.WriteByte('[')
			for i, it := range v.items {
				if i > 0 {
					b.WriteByte(',')
				}
				walk(it)
			}
			b.WriteByte(']')
		case "string":
			b.WriteString(strconv.Quote(v.text))
		default:
			b.WriteString(v.text)
		}
	}
	walk(v)
	return b.String()
}

// Compare lists how next's -o json differs from base's. Identical bytes have no difference; output that
// differs and is not JSON on both sides is an error, since nothing can then be said about its contract.
func Compare(base, next []byte) ([]Change, error) {
	if bytes.Equal(base, next) {
		return nil, nil
	}
	b, err := decodeJSONAnswer(base)
	if err != nil {
		return nil, fmt.Errorf("the base binary's output differs and is not JSON: %v", err)
	}
	n, err := decodeJSONAnswer(next)
	if err != nil {
		return nil, fmt.Errorf("the new binary's output differs and is not JSON: %v", err)
	}
	var changes []Change
	switch {
	case len(b) == 1 && len(n) == 1:
		compareJSONValue("", b[0], n[0], &changes)
	case len(b) < 2:
		// A script reads one document as one value (json.loads, JSON.parse, json.Unmarshal of the whole output):
		// one that becomes none or several is not that value any more.
		changes = append(changes, Change{"retyped", "", documents(len(b)) + " became " + documents(len(n))})
	default:
		// The base already answered several documents, one per line: they are a list by position.
		compareJSONValue("", &jsonValue{kind: "array", items: b}, &jsonValue{kind: "array", items: n}, &changes)
	}
	return changes, nil
}

func documents(n int) string {
	switch n {
	case 0:
		return "no document"
	case 1:
		return "one document"
	}
	return strconv.Itoa(n) + " documents"
}

func jsonKeyPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func compareJSONValue(path string, b, n *jsonValue, changes *[]Change) {
	if b.kind != n.kind {
		*changes = append(*changes, Change{"retyped", path, b.kind + " became " + n.kind})
		return
	}
	switch b.kind {
	case "object":
		compareJSONObject(path, b, n, changes)
	case "array":
		compareJSONArray(path, b, n, changes)
	default:
		if b.text != n.text {
			*changes = append(*changes, Change{"changed", path, canonicalJSON(b) + " became " + canonicalJSON(n)})
		}
	}
}

// commonOrder reports whether the names both lists hold come in the same order in each.
func commonOrder(base, next []string) (same bool, baseOrder, nextOrder []string) {
	inNext := make(map[string]bool, len(next))
	for _, k := range next {
		inNext[k] = true
	}
	inBase := make(map[string]bool, len(base))
	for _, k := range base {
		inBase[k] = true
		if inNext[k] {
			baseOrder = append(baseOrder, k)
		}
	}
	for _, k := range next {
		if inBase[k] {
			nextOrder = append(nextOrder, k)
		}
	}
	return strings.Join(baseOrder, "\x00") == strings.Join(nextOrder, "\x00"), baseOrder, nextOrder
}

// matchRemoved pairs what base has and next lacks with what next adds: an added entry equal to a removed one is
// that entry under another name (renamed); a removed one without its pair is removed; an added one without, added.
func matchRemoved(removed, added []string, same func(r, a string) bool, at func(string) string, changes *[]Change) {
	used := make(map[string]bool, len(added))
	for _, r := range removed {
		pair := ""
		for _, a := range added {
			if !used[a] && same(r, a) {
				pair = a
				break
			}
		}
		if pair != "" {
			used[pair] = true
			*changes = append(*changes, Change{"renamed", at(r), "now " + at(pair)})
		} else {
			*changes = append(*changes, Change{"removed", at(r), ""})
		}
	}
	for _, a := range added {
		if !used[a] {
			*changes = append(*changes, Change{"added", at(a), ""})
		}
	}
}

func compareJSONObject(path string, b, n *jsonValue, changes *[]Change) {
	var removed, added []string
	for _, k := range b.keys {
		if _, ok := n.fields[k]; !ok {
			removed = append(removed, k)
		}
	}
	for _, k := range n.keys {
		if _, ok := b.fields[k]; !ok {
			added = append(added, k)
		}
	}
	matchRemoved(removed, added,
		func(r, a string) bool { return canonicalJSON(b.fields[r]) == canonicalJSON(n.fields[a]) },
		func(k string) string { return jsonKeyPath(path, k) }, changes)
	if same, bo, no := commonOrder(b.keys, n.keys); !same {
		*changes = append(*changes, Change{"reordered", path, "keys " + strings.Join(bo, ",") + " now " + strings.Join(no, ",")})
	}
	for _, k := range b.keys {
		if nv, ok := n.fields[k]; ok {
			compareJSONValue(jsonKeyPath(path, k), b.fields[k], nv, changes)
		}
	}
}

// jsonIdentityKeys are the fields that name an entry of a list (a doctor check's name): such a list is compared
// entry by entry by that name, so an added entry or a new order is not read as every later entry changing.
var jsonIdentityKeys = []string{"name", "id", "key"}

// identityOf is an entry's name under key, or nil when the entry carries none (not an object, no such field, or one
// that is not a string).
func identityOf(it *jsonValue, key string) *jsonValue {
	if it.kind != "object" {
		return nil
	}
	if f := it.fields[key]; f != nil && f.kind == "string" {
		return f
	}
	return nil
}

// listIdentity is the field that names every entry of items once, or "". It is read from the base list: what the
// previous binary named is what a script selects by, so the new list is held to it.
func listIdentity(items []*jsonValue) string {
	for _, key := range jsonIdentityKeys {
		seen := map[string]bool{}
		ok := len(items) > 0
		for _, it := range items {
			f := identityOf(it, key)
			if f == nil || seen[f.text] {
				ok = false
				break
			}
			seen[f.text] = true
		}
		if ok {
			return key
		}
	}
	return ""
}

func compareJSONArray(path string, b, n *jsonValue, changes *[]Change) {
	key := listIdentity(b.items)
	if key == "" && len(b.items) == 0 {
		key = listIdentity(n.items) // every entry is added: named, when the new list names them
	}
	if key != "" {
		bm, bo := map[string]*jsonValue{}, []string{}
		for _, it := range b.items {
			bm[it.fields[key].text] = it
			bo = append(bo, it.fields[key].text)
		}
		// The new list is held to the base's names: an entry without one, or a name said twice, is not the list a
		// script selected from by name (two answers for one name, or an entry it cannot select).
		nm, no := map[string]*jsonValue{}, []string{}
		for i, it := range n.items {
			f := identityOf(it, key)
			switch {
			case f == nil:
				*changes = append(*changes, Change{"removed", fmt.Sprintf("%s[%d].%s", path, i, key), ""})
			case nm[f.text] != nil:
				*changes = append(*changes, Change{"changed", path, key + "=" + f.text + " twice"})
			default:
				nm[f.text] = it
				no = append(no, f.text)
			}
		}
		var removed, added []string
		for _, id := range bo {
			if nm[id] == nil {
				removed = append(removed, id)
			}
		}
		for _, id := range no {
			if bm[id] == nil {
				added = append(added, id)
			}
		}
		at := func(id string) string { return fmt.Sprintf("%s[%s=%s]", path, key, id) }
		without := func(v *jsonValue) string {
			c := &jsonValue{kind: "object", fields: map[string]*jsonValue{}}
			for _, k := range v.keys {
				if k != key {
					c.keys = append(c.keys, k)
					c.fields[k] = v.fields[k]
				}
			}
			return canonicalJSON(c)
		}
		matchRemoved(removed, added, func(r, a string) bool { return without(bm[r]) == without(nm[a]) }, at, changes)
		if same, bOrder, nOrder := commonOrder(bo, no); !same {
			*changes = append(*changes, Change{"reordered", path, key + "s " + strings.Join(bOrder, ",") + " now " + strings.Join(nOrder, ",")})
		}
		for _, id := range bo {
			if nv := nm[id]; nv != nil {
				compareJSONValue(at(id), bm[id], nv, changes)
			}
		}
		return
	}
	scalars := func(items []*jsonValue) bool {
		for _, it := range items {
			if it.kind == "object" || it.kind == "array" {
				return false
			}
		}
		return true
	}
	if scalars(b.items) && scalars(n.items) {
		// A list of values: each value is the entry. One that goes is removed, one that comes is added.
		count := func(items []*jsonValue) (map[string]int, []string) {
			m, order := map[string]int{}, []string{}
			for _, it := range items {
				c := canonicalJSON(it)
				m[c]++
				order = append(order, c)
			}
			return m, order
		}
		bc, bo := count(b.items)
		nc, no := count(n.items)
		// kept is base's values that next still has, in base's order (a value base holds more times than next keeps
		// its first occurrences).
		var kept []string
		left := map[string]int{}
		for v, c := range nc {
			left[v] = c
		}
		for _, v := range bo {
			if left[v] > 0 {
				kept = append(kept, v)
				left[v]--
			}
		}
		for _, v := range bo {
			if bc[v] > nc[v] {
				*changes = append(*changes, Change{"removed", fmt.Sprintf("%s[%s]", path, v), ""})
				bc[v] = nc[v]
			}
		}
		for _, v := range no {
			if nc[v] > bc[v] {
				*changes = append(*changes, Change{"added", fmt.Sprintf("%s[%s]", path, v), ""})
				nc[v] = bc[v]
			}
		}
		// A script reads a list of values by position too (the first mode): the values it keeps keep their order
		// and lead the list, and a new one may only come after them. Any other order is a change, never «reordered».
		if strings.Join(no[:len(kept)], ",") != strings.Join(kept, ",") {
			*changes = append(*changes, Change{"changed", path, "order " + strings.Join(bo, ",") + " became " + strings.Join(no, ",")})
		}
		return
	}
	// A list of objects without a name: entry by position. An entry past base's end is added; one past next's, removed.
	for i := range b.items {
		at := fmt.Sprintf("%s[%d]", path, i)
		if i >= len(n.items) {
			*changes = append(*changes, Change{"removed", at, ""})
			continue
		}
		compareJSONValue(at, b.items[i], n.items[i], changes)
	}
	for i := len(b.items); i < len(n.items); i++ {
		*changes = append(*changes, Change{"added", fmt.Sprintf("%s[%d]", path, i), ""})
	}
}
