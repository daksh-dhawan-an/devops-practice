APP_NAME := devops-portfolio
IMAGE_TAG ?= latest

.PHONY: run dev test vet build docker-build docker-run helm-lint k8s-apply

run:
	go run main.go

dev:
	APP_ENV=development go run main.go

vet:
	go vet ./...

test:
	go test -v -race -cover ./...

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(APP_NAME) .

docker-build:
	docker build -t $(APP_NAME):$(IMAGE_TAG) .

docker-run:
	docker run --rm -p 8080:8080 -e APP_ENV=production $(APP_NAME):$(IMAGE_TAG)

helm-lint:
	helm lint helm/devops-portfolio

k8s-apply:
	kubectl apply -f k8s/
