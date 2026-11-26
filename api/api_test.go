package api

import "testing"

func TestLoad(t *testing.T) {
	doc, err := Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if doc.OpenAPI != "3.1.0" {
		t.Errorf("openapi = %q, want 3.1.0", doc.OpenAPI)
	}
}
