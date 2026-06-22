package cache

import (
	"context"
	"fmt"
	"strconv"
	"time"
	"typeahead/internal/models"
	"typeahead/internal/ring"

	"github.com/redis/go-redis/v9"
)

type Cache interface {
	GetSuggestions(prefix string) ([]models.Suggestion, error)
	SetSuggestions(prefix string, suggestions []models.Suggestion, ttl time.Duration) error
	UpdateScore(prefix string, query string, score float64) error
	UpdateTrending(query string, score float64) error
	GetTrending(limit int) ([]models.Suggestion, error)
	GetMeta(query string) (int, time.Time, error)
	SetMeta(query string, count int, lastSearched time.Time) error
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

const defaultSuggestionLimit = 10

func (c *RedisCache) GetSuggestions(prefix string) ([]models.Suggestion, error) {
	return c.getZSetTop("prefix:"+prefix, defaultSuggestionLimit)
}

func (c *RedisCache) SetSuggestions(prefix string, suggestions []models.Suggestion, ttl time.Duration) error {
	key := "prefix:" + prefix
	node, err := c.ring.GetNode(key)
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
	if err := client.ZAdd(context.Background(), key, addSuggestions...).Err(); err != nil {
		return err
	}
	if err := client.Expire(context.Background(), key, ttl).Err(); err != nil {
		return err
	}

	return nil
}

func (c *RedisCache) UpdateScore(prefix string, query string, score float64) error {
	key := "prefix:" + prefix
	node, err := c.ring.GetNode(key)
	if err != nil {
		return err
	}
	client := c.clients[node]

	if err := client.ZAdd(context.Background(), key, redis.Z{
		Score:  score,
		Member: query,
	}).Err(); err != nil {
		return err
	}

	return nil
}

func (c *RedisCache) UpdateTrending(query string, score float64) error {
	node, err := c.ring.GetNode("trending:all")
	if err != nil {
		return err
	}
	client := c.clients[node]

	return client.ZAdd(context.Background(), "trending:all", redis.Z{
		Score:  score,
		Member: query,
	}).Err()
}

func (c *RedisCache) GetTrending(limit int) ([]models.Suggestion, error) {
	return c.getZSetTop("trending:all", limit)
}

func (c *RedisCache) getZSetTop(key string, limit int) ([]models.Suggestion, error) {
	node, err := c.ring.GetNode(key)
	if err != nil {
		return nil, err
	}

	client := c.clients[node]
	ZRangeResults, err := client.ZRangeArgsWithScores(context.Background(), redis.ZRangeArgs{
		Key:     key,
		Start:   "+inf",
		Stop:    "-inf",
		ByScore: true,
		Rev:     true,
		Count:   int64(limit),
		Offset:  0,
	}).Result()

	if err != nil {
		return nil, err
	}

	if len(ZRangeResults) == 0 {
		return nil, &CacheMissError{Prefix: key}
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

func (c *RedisCache) GetMeta(query string) (int, time.Time, error) {
	key := "meta:" + query
	node, err := c.ring.GetNode(key)
	if err != nil {
		return 0, time.Time{}, err
	}

	client := c.clients[node]
	result, err := client.HGetAll(context.Background(), key).Result()
	if err != nil {
		return 0, time.Time{}, err
	}
	if len(result) == 0 {
		return 0, time.Now(), nil
	}
	resultCount, err := strconv.Atoi(result["count"])
	if err != nil {
		return 0, time.Time{}, err
	}

	lastSearched, err := strconv.ParseInt(result["last_searched"], 10, 64)
	if err != nil {
		return 0, time.Time{}, err
	}
	lastSearchedTime := time.Unix(lastSearched, 0)

	return resultCount, lastSearchedTime, nil
}

func (c *RedisCache) SetMeta(query string, count int, lastSearched time.Time) error {
	key := "meta:" + query
	node, err := c.ring.GetNode(key)
	if err != nil {
		return err
	}

	client := c.clients[node]
	if err := client.HSet(context.Background(), key,
		"count", strconv.Itoa(count),
		"last_searched", strconv.FormatInt(lastSearched.Unix(), 10),
	).Err(); err != nil {
		return err
	}

	return nil
}

func (c *RedisCache) Delete(prefix string) error {
	key := "prefix:" + prefix
	node, err := c.ring.GetNode(key)
	if err != nil {
		return err
	}
	client := c.clients[node]

	if err := client.Del(context.Background(), key).Err(); err != nil {
		return err
	}
	return nil
}
