.PHONY: test race vet build source
test:
	go test ./...
race:
	go test -race ./internal/... ./cmd/offlinebridge
vet:
	go vet ./...
build:
	go build -buildvcs=false -trimpath -o offlinebridge ./cmd/offlinebridge
source:
	python3 tools/package-source.py
