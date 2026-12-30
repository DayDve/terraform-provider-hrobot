// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"reflect"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

const formSchemaDoc = `
openapi: 3.1.0
info: {title: test, version: "1"}
paths: {}
components:
  schemas:
    Form:
      type: object
      properties:
        name: {type: string}
        port: {type: integer}
        ratio: {type: number}
        active: {type: [boolean, "null"]}
        authorized_key: {type: array, items: {type: string}}
        rules:
          type: object
          properties:
            input:
              type: array
              items:
                type: object
                properties:
                  name: {type: string}
                  dst_port: {type: string}
`

func formSchema(t *testing.T) *openapi3.SchemaRef {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData([]byte(formSchemaDoc))
	if err != nil {
		t.Fatal(err)
	}
	return doc.Components.Schemas["Form"]
}

func TestDecodeForm(t *testing.T) {
	tests := []struct {
		name string
		form string
		want map[string]any
	}{
		{
			name: "scalars are typed by the schema",
			form: "name=web&port=22&ratio=1.5&active=true",
			want: map[string]any{"name": "web", "port": int64(22), "ratio": 1.5, "active": true},
		},
		{
			name: "array with empty brackets",
			form: "authorized_key[]=a&authorized_key[]=b",
			want: map[string]any{"authorized_key": []any{"a", "b"}},
		},
		{
			name: "empty array",
			form: "rules[input]=",
			want: map[string]any{"rules": map[string]any{"input": []any{}}},
		},
		{
			name: "array given as a plain key, left for the schema to refuse",
			form: "authorized_key=a",
			want: map[string]any{"authorized_key": "a"},
		},
		{
			name: "nested objects in arrays",
			form: "rules[input][1][name]=web&rules[input][0][name]=ssh&rules[input][0][dst_port]=22",
			want: map[string]any{"rules": map[string]any{"input": []any{
				map[string]any{"name": "ssh", "dst_port": "22"},
				map[string]any{"name": "web"},
			}}},
		},
		{
			name: "unconvertible values are left for the validation",
			form: "port=ssh&unknown=x",
			want: map[string]any{"port": "ssh", "unknown": "x"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeForm(strings.NewReader(tt.form), nil, formSchema(t), nil)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("decodeForm() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestDecodeFormErrors(t *testing.T) {
	for _, form := range []string{
		"name=a&name=b",                    // repeated plain key
		"rules[input]=x&rules[input][0]=y", // value and structure at once
		"rules[input][5][name]=x",          // gap in indices
		"rules[input][-1][name]=x",         // negative index
		"authorized_key[foo]=a",            // non-numeric index of an array
		"rules[input][][name]=x",           // empty brackets in the middle
		"rules[input=x",                    // unclosed bracket
		"a[b]c=x",                          // text after a bracket
		"a[b[c]]=x",                        // nested bracket
		"[a]=x",                            // no name
		"a]b=x",                            // closing bracket in the name
	} {
		if _, err := decodeForm(strings.NewReader(form), nil, formSchema(t), nil); err == nil {
			t.Errorf("decodeForm(%q) succeeded", form)
		}
	}
}
