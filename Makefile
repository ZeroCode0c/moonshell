BINARY = moonshell
CMD    = ./cmd/moonshell

.PHONY: build run clean

build:
	CGO_ENABLED=0 go build -ldflags="-s -w" -o $(BINARY) $(CMD)

run: build
	./$(BINARY)

clean:
	rm -f $(BINARY)
