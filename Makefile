APP_NAME := devops-portfolio
IMAGE_TAG ?= latest
APP_VERSION ?= 1.0.0
GIT_COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)

.PHONY: run dev fmt-check test vet build docker-build docker-run helm-lint helm-template k8s-apply

run:
	go run main.go

dev:
	APP_ENV=development go run main.go

fmt-check:
	@test -z "$$(gofmt -l .)" || (echo "Unformatted Go files:"; gofmt -l .; exit 1)

vet:
	go vet ./...

test:
	go test -v -race -cover ./...

build:
	CGO_ENABLED=0 go build -trimpath \
		-ldflags="-s -w -X main.buildVersion=$(APP_VERSION) -X main.buildCommit=$(GIT_COMMIT)" \
		-o bin/$(APP_NAME) .

docker-build:
	docker build --build-arg APP_VERSION=$(APP_VERSION) --build-arg GIT_COMMIT=$(GIT_COMMIT) -t $(APP_NAME):$(IMAGE_TAG) .

docker-run:
	docker run --rm -p 8080:8080 -p 127.0.0.1:9090:9090 -e APP_ENV=production $(APP_NAME):$(IMAGE_TAG)

helm-lint:
	helm lint helm/devops-portfolio

helm-template:
	helm template devops-portfolio helm/devops-portfolio > /dev/null

k8s-apply:
	kubectl apply -f k8s/
