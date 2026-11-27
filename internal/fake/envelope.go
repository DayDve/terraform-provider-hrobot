package fake

import (
	"net/http"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

// envelope wraps an object the way Robot does: {"<name>": {...}}.
func envelope[T any](name string, v *T) map[string]*T {
	return map[string]*T{name: v}
}

// writeList sends items in envelopes. Robot reports an empty list as 404 with the given code.
func writeList[T any](w http.ResponseWriter, name string, items []T, notFoundCode, notFoundMessage string) {
	if len(items) == 0 {
		api.WriteError(w, http.StatusNotFound, notFoundCode, notFoundMessage)
		return
	}
	out := make([]map[string]*T, len(items))
	for i := range items {
		out[i] = envelope(name, &items[i])
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// writeInvalid reports an input parameter with an invalid value.
func writeInvalid(w http.ResponseWriter, field string) {
	api.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
		"status":  http.StatusBadRequest,
		"code":    "INVALID_INPUT",
		"message": "Invalid input parameters",
		"missing": nil,
		"invalid": []string{field},
	}})
}
