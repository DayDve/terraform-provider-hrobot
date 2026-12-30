// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
)

// Robot forms are PHP-style (key[]=a, rules[input][0][name]=ssh), which the built-in
// kin-openapi decoder cannot handle; this one makes the spec describe plain nested objects.
func init() {
	openapi3filter.RegisterBodyDecoder("application/x-www-form-urlencoded", decodeForm)
}

// decodeForm decodes a PHP-style form into nested values shaped and typed by the schema.
func decodeForm(body io.Reader, _ http.Header, schema *openapi3.SchemaRef, _ openapi3filter.EncodingFn) (any, error) {
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	values, err := url.ParseQuery(string(data))
	if err != nil {
		return nil, err
	}

	tree := map[string]any{}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		path, err := splitKey(key)
		if err != nil {
			return nil, err
		}
		for _, v := range values[key] {
			if err := insert(tree, path, v); err != nil {
				return nil, fmt.Errorf("form field %q: %w", key, err)
			}
		}
	}
	return shape(tree, schemaOf(schema))
}

// splitKey splits "rules[input][0][name]" into [rules input 0 name] and "key[]" into [key ""].
// Empty brackets are accepted only at the end: in the middle their meaning would depend
// on the order of the fields, and Robot uses explicit indices there.
func splitKey(key string) ([]string, error) {
	name, rest, found := strings.Cut(key, "[")
	if name == "" || strings.ContainsRune(name, ']') {
		return nil, fmt.Errorf("malformed form field %q", key)
	}
	path := []string{name}
	if !found {
		return path, nil
	}
	rest = "[" + rest
	for rest != "" {
		end := strings.IndexByte(rest, ']')
		if rest[0] != '[' || end < 0 {
			return nil, fmt.Errorf("malformed form field %q", key)
		}
		seg := rest[1:end]
		rest = rest[end+1:]
		if strings.ContainsRune(seg, '[') || (seg == "" && rest != "") {
			return nil, fmt.Errorf("malformed form field %q", key)
		}
		path = append(path, seg)
	}
	return path, nil
}

// insert stores value at path in a tree of maps; an empty segment appends,
// i.e. takes the next index.
func insert(node map[string]any, path []string, value string) error {
	last := len(path) - 1
	for i, seg := range path {
		if seg == "" {
			seg = strconv.Itoa(len(node))
		}
		if i == last {
			if _, exists := node[seg]; exists {
				return errors.New("set more than once")
			}
			node[seg] = value
			return nil
		}
		child, exists := node[seg]
		if !exists {
			child = map[string]any{}
			node[seg] = child
		}
		next, ok := child.(map[string]any)
		if !ok {
			return errors.New("is both a value and a structure")
		}
		node = next
	}
	return nil
}

// shape turns maps with indices into slices where the schema expects arrays and
// converts leaves to the schema types. Values it cannot convert are left as they
// are for the schema validation to report.
func shape(v any, s *openapi3.Schema) (any, error) {
	switch {
	case s == nil:
		return v, nil
	case s.Type.Includes(openapi3.TypeArray):
		return shapeArray(v, s.Items)
	case s.Type.Includes(openapi3.TypeObject):
		m, ok := v.(map[string]any)
		if !ok {
			return v, nil
		}
		out := make(map[string]any, len(m))
		for k, x := range m {
			var err error
			if out[k], err = shape(x, schemaOf(s.Properties[k])); err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
		}
		return out, nil
	default:
		return convertLeaf(v, s), nil
	}
}

func shapeArray(v any, items *openapi3.SchemaRef) (any, error) {
	if v == "" { // key= is an empty array, as Robot reads rules[output]=
		return []any{}, nil
	}
	m, ok := v.(map[string]any)
	if !ok { // a plain value, e.g. key=a instead of key[]=a: left for the schema to refuse
		return v, nil
	}
	out := make([]any, len(m))
	for k, x := range m {
		i, err := strconv.Atoi(k)
		if err != nil || i < 0 || i >= len(m) {
			return nil, fmt.Errorf("index %q is not one of 0..%d", k, len(m)-1)
		}
		if out[i], err = shape(x, schemaOf(items)); err != nil {
			return nil, fmt.Errorf("%d: %w", i, err)
		}
	}
	return out, nil
}

func convertLeaf(v any, s *openapi3.Schema) any {
	str, ok := v.(string)
	if !ok {
		return v
	}
	switch {
	case s.Type.Includes(openapi3.TypeInteger):
		if n, err := strconv.ParseInt(str, 10, 64); err == nil {
			return n
		}
	case s.Type.Includes(openapi3.TypeNumber):
		if n, err := strconv.ParseFloat(str, 64); err == nil {
			return n
		}
	case s.Type.Includes(openapi3.TypeBoolean):
		if b, err := strconv.ParseBool(str); err == nil {
			return b
		}
	}
	return str
}

func schemaOf(ref *openapi3.SchemaRef) *openapi3.Schema {
	if ref == nil {
		return nil
	}
	return ref.Value
}
