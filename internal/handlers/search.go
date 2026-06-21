package handlers

import (
	"encoding/json"
	"net/http"

	"typeahead/internal/buffer"
)

type SearchHandler struct {
	adder buffer.Adder
}

func NewSearchHandler(a buffer.Adder) *SearchHandler {
	return &SearchHandler{adder: a}
}

func (h *SearchHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	query := r.FormValue("q")
	if query == "" {
		http.Error(w, "missing query", http.StatusBadRequest)
		return
	}

	h.adder.Add(query)

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]string{"message": "Searched"}); err != nil {
		http.Error(w, "encoding error", http.StatusInternalServerError)
	}
}
