package handlers

import (
	"encoding/json"
	"net/http"

	"typeahead/internal/models"
)

type Suggester interface {
	Suggest(prefix string) ([]models.Suggestion, error)
}

type SuggestHandler struct {
	suggester Suggester
}

func NewSuggestHandler(s Suggester) *SuggestHandler {
	return &SuggestHandler{suggester: s}
}

func (h *SuggestHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("q")

	suggestions, err := h.suggester.Suggest(prefix)
	if err != nil {
		suggestions = []models.Suggestion{}
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(suggestions); err != nil {
		http.Error(w, "encoding error", http.StatusInternalServerError)
	}
}
