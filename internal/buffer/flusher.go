package buffer

import (
	"time"

	"typeahead/internal/cache"
	"typeahead/internal/ranking"
)

type Flusher interface {
	Flush(counts map[string]int) error
}

type BatchFlusher struct {
	cache  cache.Cache
	ranker ranking.Ranker
}

func NewBatchFlusher(c cache.Cache, r ranking.Ranker) *BatchFlusher {
	return &BatchFlusher{cache: c, ranker: r}
}

func (f *BatchFlusher) Flush(counts map[string]int) error {
	for query, delta := range counts {
		existingCount, lastSearched, err := f.cache.GetMeta(query)
		if err != nil {
			return err
		}

		newCount := existingCount + delta
		score := f.ranker.Score(query, newCount, lastSearched)

		if err := f.cache.SetMeta(query, newCount, time.Now()); err != nil {
			return err
		}

		for _, prefix := range DerivePrefixes(query) {
			if err := f.cache.UpdateScore(prefix, query, score); err != nil {
				return err
			}
		}

		if err := f.cache.UpdateScore("trending:all", query, score); err != nil {
			return err
		}
	}

	return nil
}

func DerivePrefixes(query string) []string {
	runes := []rune(query)
	prefixes := make([]string, 0, len(runes))
	for i := 1; i <= len(runes); i++ {
		prefixes = append(prefixes, string(runes[:i]))
	}
	return prefixes
}
