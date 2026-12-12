.PHONY: build test race run evals fmt lint

build:
	go build -o bin/alert-engine ./cmd/server

test:
	go test ./...

race:
	go test -race ./...

fmt:
	gofmt -w ./app ./cmd ./internal

run: build
	DATABASE_PATH=./data/engine.db CANDLES_PATH=evals/public_candles.json EVAL_TOKEN=$${EVAL_TOKEN:-dev-token} PORT=8080 ./bin/alert-engine serve

evals:
	python3 evals/run_evals.py --url http://localhost:8080 --cases evals/public_cases.json --only validation,crud,daily,fundamentals

deploy:
	./scripts/deploy.sh
