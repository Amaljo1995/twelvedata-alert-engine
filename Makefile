.PHONY: build test race run evals evals-stream loadtest creditstest parity fmt lint

build:
	go build -o bin/alert-engine ./cmd/server
	go build -o bin/loadtest ./cmd/loadtest

test:
	go test ./...

race:
	go test -race ./...

fmt:
	gofmt -w ./app ./cmd ./internal

lint:
	golangci-lint run ./...

run: build
	DATABASE_PATH=./data/engine.db CANDLES_PATH=evals/public_candles.json PORT=8080 ./bin/alert-engine serve

evals:
	python3 evals/run_evals.py --url http://localhost:8080 --cases evals/public_cases.json --only validation,crud,daily,fundamentals

evals-stream:
	python3 evals/run_evals.py --url http://localhost:8080 --cases evals/public_cases.json --only validation,crud,stream --stream-wait 90

loadtest: build
	./bin/loadtest -url http://localhost:8080 -users 200 -rules 10 -ticks 5000

creditstest:
	go run ./cmd/creditstest -users 500 -symbols 500 -requests 20

parity:
	go run ./scripts/indicator_parity.go

deploy:
	./scripts/deploy.sh
