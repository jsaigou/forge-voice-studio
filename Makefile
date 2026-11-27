.PHONY: build run dev test vet fmt tidy docker clean

BINARY := voice-studio

build:
	go build -trimpath -ldflags="-s -w" -o ./$(BINARY) ./cmd/voice-studio

run: build
	./$(BINARY) -listen 127.0.0.1:8090 -data ./data

dev:
	go run ./cmd/voice-studio -dev -listen 127.0.0.1:8090 -data ./data

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -s -w .

tidy:
	go mod tidy

docker:
	docker build -t voice-studio:dev .

clean:
	rm -f ./$(BINARY)
