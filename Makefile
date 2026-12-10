.PHONY: build test up e2e
build:
	cd backend && go build -trimpath -o ../bin/kkk-share .
	npm --prefix web run build
test:
	cd backend && go vet ./... && go test -race ./...
up:
	docker compose up --build -d
e2e:
	npm --prefix web test
