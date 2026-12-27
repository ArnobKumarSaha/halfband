.PHONY: build fmt vet run

build:
	CGO_ENABLED=0 go build -trimpath -o bin/halfband .

fmt:
	gofmt -w .

vet:
	go vet ./...

run: build
	./bin/halfband serve
