.PHONY: build test cover fuzz clean

build:
	go build ./...

test:
	go test ./...

cover:
	go test -coverprofile=coverage.out ./...
	@go tool cover -func=coverage.out | tail -1
	@awk -F'[:, ]' 'NR > 1 && $$NF == 0 { print $$1 ":" $$2 }' coverage.out

fuzz:
	go test -run '^$$' -fuzz FuzzRoundTrip -fuzztime 60s .

clean:
	rm -f *.test coverage.out coverage.html
