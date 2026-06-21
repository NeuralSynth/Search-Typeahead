package bootstrap

import (
	"time"

	"typeahead/internal/cache"
	"typeahead/internal/config"
	"typeahead/internal/ranking"
	"typeahead/internal/ring"
)

func InitializeRing(cfg *config.Config) ring.Ring {
	r := ring.NewHashRing()
	for _, node := range cfg.RedisNodes {
		r.AddNode(node, cfg.VirtualNodes)
	}
	return r
}

func InitializeCache(cfg *config.Config, r ring.Ring) cache.Cache {
	return cache.NewRedisCache(r, cfg.RedisNodes, cfg.CacheTTL, cfg.RedisPoolSize)
}

func InitializeRanker(cfg *config.Config) ranking.Ranker {
	switch cfg.RankingMode {
	case "decay":
		return ranking.NewDecayRanker(cfg.DecayLambda, time.Now)
	default:
		return ranking.NewBasicRanker()
	}
}
