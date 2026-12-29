.PHONY: build run test vet fmt tidy

BINARY := bin/weather-service-be

build:
	go build -o $(BINARY) ./cmd/api

run:
	go run ./cmd/api

test:
	go test -v -race ./...

vet:
	go vet ./...

fmt:
	gofmt -s -w .

tidy:
	go mod tidy
