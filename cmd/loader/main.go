package main

import (
	"encoding/csv"
	"flag"
	"io"
	"log"
	"os"
	"strconv"
	"time"

	"typeahead/internal/bootstrap"
	"typeahead/internal/buffer"
	"typeahead/internal/cache"
	"typeahead/internal/config"
	"typeahead/internal/ranking"
)

type seedRow struct {
	query string
	count int
}

func main() {
	var (
		csvPath    string
		batchSize  int
		maxRetries int
	)
	flag.StringVar(&csvPath, "csv", "data/queries.csv", "path to the preprocessed query,count CSV seed file")
	flag.IntVar(&batchSize, "batch", 1000, "number of rows per write batch")
	flag.IntVar(&maxRetries, "retries", 3, "max retry attempts per failed batch")
	flag.Parse()

	cfg := config.Load()
	r := bootstrap.InitializeRing(cfg)
	c := bootstrap.InitializeCache(cfg, r)
	ranker := bootstrap.InitializeRanker(cfg)

	file, err := os.Open(csvPath)
	if err != nil {
		log.Fatalf("open csv %s: %v", csvPath, err)
	}
	defer file.Close()

	reader := csv.NewReader(file)
	reader.FieldsPerRecord = -1

	batch := make([]seedRow, 0, batchSize)
	total := 0
	loaded := 0

	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := writeBatchWithRetry(c, ranker, batch, maxRetries); err != nil {
			log.Printf("batch of %d dropped after retries: %v", len(batch), err)
		} else {
			loaded += len(batch)
		}
		batch = batch[:0]
	}

	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Printf("skipping malformed line: %v", err)
			continue
		}
		if len(record) < 2 {
			continue
		}

		count, err := strconv.Atoi(record[1])
		if err != nil {
			continue
		}

		total++
		batch = append(batch, seedRow{query: record[0], count: count})
		if len(batch) >= batchSize {
			flush()
		}
	}
	flush()

	log.Printf("seed complete: %d rows read, %d loaded into redis", total, loaded)
}

func writeBatchWithRetry(c cache.Cache, ranker ranking.Ranker, batch []seedRow, maxRetries int) error {
	var err error
	backoff := 200 * time.Millisecond
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			time.Sleep(backoff)
			backoff *= 2
		}
		if err = writeBatch(c, ranker, batch); err == nil {
			return nil
		}
		log.Printf("batch write attempt %d failed: %v", attempt+1, err)
	}
	return err
}

func writeBatch(c cache.Cache, ranker ranking.Ranker, batch []seedRow) error {
	now := time.Now()
	for _, row := range batch {
		if err := c.SetMeta(row.query, row.count, now); err != nil {
			return err
		}

		score := ranker.Score(row.query, row.count, now)

		for _, prefix := range buffer.DerivePrefixes(row.query) {
			if err := c.UpdateScore(prefix, row.query, score); err != nil {
				return err
			}
		}

		if err := c.UpdateTrending(row.query, score); err != nil {
			return err
		}
	}
	return nil
}
