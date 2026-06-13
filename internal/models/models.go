package models

import "time"

type Suggestion struct {
	Query          string
	Score          float64
	LastSearchedAt time.Time
}
