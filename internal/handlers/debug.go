package handlers

import (
	"encoding/json"
	"net/http"

	"typeahead/internal/cache"
	"typeahead/internal/models"
	"typeahead/internal/ring"
)

type DebugHandler struct {
	ring  ring.Ring
	cache cache.Cache
}

func NewDebugHandler(r ring.Ring, c cache.Cache) *DebugHandler {
	return &DebugHandler{ring: r, cache: c}
}

type debugResponse struct {
	Key      string              `json:"key"`
	Node     string              `json:"node"`
	Trending []models.Suggestion `json:"trending"`
}

func (h *DebugHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("q")

	resp := debugResponse{Key: key}

	if key != "" {
		node, err := h.ring.GetNode(key)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		resp.Node = node
	}

	trending, err := h.cache.GetTrending(10)
	if err == nil {
		resp.Trending = trending
	} else {
		resp.Trending = []models.Suggestion{}
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		http.Error(w, "encoding error", http.StatusInternalServerError)
	}
}
