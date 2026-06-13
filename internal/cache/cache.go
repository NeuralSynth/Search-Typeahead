package cache

import (
	"context"
	"fmt"
	"time"
	"typeahead/internal/models"
	"typeahead/internal/ring"

	"github.com/redis/go-redis/v9"
)

type Cache interface {
	GetSuggestions(prefix string) ([]models.Suggestion, error)
	SetSuggestions(prefix string, suggestions []models.Suggestion, ttl time.Duration) error
	UpdateScore(prefix string, query string, score float64) error
	Delete(prefix string) error
}

type RedisCache struct {
	ring     ring.Ring
	clients  map[string]*redis.Client
	ttl      time.Duration
	poolSize int
}

func NewRedisCache(ring ring.Ring, nodes []string, ttl time.Duration, poolSize int) *RedisCache {
	clients := make(map[string]*redis.Client)

	for _, node := range nodes {
		clients[node] = redis.NewClient(&redis.Options{
			Addr:     node,
			PoolSize: poolSize,
		})
	}

	return &RedisCache{
		ring:     ring,
		clients:  clients,
		ttl:      ttl,
		poolSize: poolSize,
	}
}

type CacheMissError struct {
	Prefix string
}

func (e *CacheMissError) Error() string {
	return fmt.Sprintf("cache miss: %s", e.Prefix)
}

func (c *RedisCache) GetSuggestions(prefix string) ([]models.Suggestion, error) {

	node, err := c.ring.GetNode(prefix)
	if err != nil {
		return nil, err
	}

	client := c.clients[node]
	ZRangeResults, err := client.ZRangeArgsWithScores(context.Background(), redis.ZRangeArgs{
		Key:     "prefix:" + prefix,
		Start:   "+inf",
		Stop:    "-inf",
		ByScore: true,
		Rev:     true,
		Count:   10,
		Offset:  0,
	}).Result()

	if err != nil {
		return nil, err
	}

	if len(ZRangeResults) == 0 {
		return nil, &CacheMissError{Prefix: prefix}
	}

	SuggestionResults := make([]models.Suggestion, len(ZRangeResults))
	for i, j := range ZRangeResults {
		SuggestionResults[i] = models.Suggestion{
			Query: j.Member.(string),
			Score: j.Score,
		}
	}

	return SuggestionResults, nil
}

func (c *RedisCache) SetSuggestions(prefix string, suggestions []models.Suggestion, ttl time.Duration) error {
	node, err := c.ring.GetNode(prefix)
	if err != nil {
		return err
	}

	client := c.clients[node]
	addSuggestions := make([]redis.Z, len(suggestions))
	for i, s := range suggestions {
		addSuggestions[i] = redis.Z{
			Score:  s.Score,
			Member: s.Query,
		}
	}
	if err := client.ZAdd(context.Background(), "prefix:"+prefix, addSuggestions...).Err(); err != nil {
		return err
	}
	if err := client.Expire(context.Background(), "prefix:"+prefix, ttl).Err(); err != nil {
		return err
	}

	return nil
}

func (c *RedisCache) UpdateScore(prefix string, query string, score float64) error {
	node, err := c.ring.GetNode(prefix)
	if err != nil {
		return err
	}
	client := c.clients[node]

	if err := client.ZAdd(context.Background(), "prefix:"+prefix, redis.Z{
		Score:  score,
		Member: query,
	}).Err(); err != nil {
		return err
	}

	return nil
}

func (c *RedisCache) Delete(prefix string) error {
	node, err := c.ring.GetNode(prefix)
	if err != nil {
		return err
	}
	client := c.clients[node]

	if err := client.Del(context.Background(), "prefix:"+prefix).Err(); err != nil {
		return err
	}
	return nil
}
