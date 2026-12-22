install:
	go build -o $(shell go env GOPATH)/bin/au ./cmd/au

build:
	go build -o au ./cmd/au
