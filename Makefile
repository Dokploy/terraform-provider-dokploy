TERRAFORM ?= $(shell command -v terraform)

.PHONY: generate generate-check build test testacc docs docs-check lint

generate:
	go generate ./...

generate-check:
	go run ./cmd/gen -root . -check

build:
	go build -o bin/terraform-provider-dokploy .

test:
	go test ./...

# Needs DOKPLOY_URL and DOKPLOY_API_KEY (scripts/bootstrap-acc.sh exports them).
testacc:
	TF_ACC=1 TF_ACC_TERRAFORM_PATH=$(TERRAFORM) go test ./... -run '^TestAcc' -v -timeout 60m

docs:
	go tool tfplugindocs generate --provider-name dokploy --rendered-provider-name Dokploy

docs-check: docs
	git diff --exit-code -- docs
	test -z "$$(git status --porcelain -- docs)"

lint:
	go vet ./...
	test -z "$$(gofmt -l .)"
