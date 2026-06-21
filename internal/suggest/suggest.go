package suggest

import (
	"errors"

	"typeahead/internal/cache"
	"typeahead/internal/models"
)

const trendingLimit = 10

type Suggester struct {
	cache cache.Cache
}

func NewSuggester(c cache.Cache) *Suggester {
	return &Suggester{cache: c}
}

func (s *Suggester) Suggest(prefix string) ([]models.Suggestion, error) {
	if prefix == "" {
		return s.handleMiss(s.cache.GetTrending(trendingLimit))
	}
	return s.handleMiss(s.cache.GetSuggestions(prefix))
}

func (s *Suggester) handleMiss(suggestions []models.Suggestion, err error) ([]models.Suggestion, error) {
	if err != nil {
		var miss *cache.CacheMissError
		if errors.As(err, &miss) {
			return []models.Suggestion{}, nil
		}
		return nil, err
	}
	return suggestions, nil
}
