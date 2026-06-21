package ranking

import (
	"math"
	"time"
)

type Ranker interface {
	Score(query string, count int, lastSearched time.Time) float64
}

type BasicRanker struct{}

func NewBasicRanker() *BasicRanker {
	return &BasicRanker{}
}

func (r *BasicRanker) Score(_ string, count int, _ time.Time) float64 {
	return float64(count)
}

type DecayRanker struct {
	lambda float64
	now    func() time.Time
}

func NewDecayRanker(lambda float64, now func() time.Time) *DecayRanker {
	if now == nil {
		now = time.Now
	}
	return &DecayRanker{lambda: lambda, now: now}
}

func (r *DecayRanker) Score(_ string, count int, lastSearched time.Time) float64 {
	hoursSince := r.now().Sub(lastSearched).Hours()
	if hoursSince < 0 {
		hoursSince = 0
	}
	return float64(count) * math.Exp(-r.lambda*hoursSince)
}
