.PHONY: dev backend frontend build test tidy helm-lint docker docker-up docker-down docker-logs sso-up agent agent-k3d

# run backend (:8080) and Vite dev server (:5173) locally
dev:
	make -j2 backend frontend

backend:
	go run ./cmd/server

frontend:
	cd web && npm run dev

build:
	cd web && npm run build
	go build -o bin/kubetide ./cmd/server
	go build -o bin/kubetide-agent ./cmd/agent

test:
	go vet ./...
	go test ./internal/...
	cd web && npx tsc --noEmit

tidy:
	go mod tidy

helm-lint:
	helm lint charts/kubetide

docker:
	docker compose build

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f

# the stack plus Keycloak and OpenLDAP with test users (see deploy/dev/sso)
sso-up:
	docker compose -f docker-compose.yml -f deploy/dev/sso/docker-compose.sso.yml up -d --build

# build the in-cluster agent image and load it into a k3d cluster: make agent-k3d CLUSTER=dev
agent:
	docker compose --profile agent build agent

agent-k3d: agent
	k3d image import kubetide-agent:latest -c $(CLUSTER)
