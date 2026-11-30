.PHONY: test vet demo preprocess up seed smoke down

# Raw Wikipedia pageview dump (only needed if data/queries.csv does not exist yet)
DUMP ?= database/pageviews-202605-user
TOP  ?= 100000

test:
	go test ./...

vet:
	go vet ./...

preprocess:
	@if [ -f data/queries.csv ]; then echo "data/queries.csv exists, skipping (rm it to regenerate)"; \
	else mkdir -p data && python3 scripts/preprocess.py $(DUMP) data/queries.csv --top $(TOP); fi

up:
	docker compose up -d --build --wait

seed:
	docker compose --profile seed run --rm loader

smoke:
	bash scripts/smoke.sh

# One command: preprocess -> up -> seed. Then open http://localhost:8080
demo: preprocess up seed
	@echo "Ready: http://localhost:8080"

down:
	docker compose down -v
