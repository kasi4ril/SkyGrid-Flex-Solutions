.PHONY: help setup up down logs restart test test-vfs test-usecases test-backend migrate build run-api run-mqtt run-cron seed clean

SHELL := /bin/bash
COMPOSE ?= docker compose
GO_ENV := GOTOOLCHAIN=local CGO_ENABLED=0 GOCACHE=/tmp/go-build GOPATH=/tmp/go

help:
	@echo "Growatt PAYG Enterprise Management Commands:"
	@echo "  make setup         - Bootstrap Python .venv, dependencies, and Go binaries after git clone"
	@echo "  make up            - Start PostgreSQL (Timescale+pgvector), EMQX, and Redis containers"
	@echo "  make down          - Stop and remove containers"
	@echo "  make logs          - View live logs from docker containers"
	@echo "  make migrate       - Run database migrations manually"
	@echo "  make test-vfs      - Run atomic VFS unit and concurrency tests"
	@echo "  make test-usecases - Run sizing calculator and guardrail tests"
	@echo "  make test-backend  - Run all Go backend tests"
	@echo "  make test          - Run all tests"
	@echo "  make build         - Compile all Go binaries"
	@echo "  make run-api       - Run API server locally"
	@echo "  make run-mqtt      - Run MQTT gateway locally"
	@echo "  make run-cron      - Run Cron scheduler locally"

setup:
	@bash ./setup.sh

up:
	$(COMPOSE) up -d

down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f

restart:
	$(COMPOSE) restart

migrate:
	@echo "Applying PostgreSQL schema migrations (lexical order)..."
	@for f in backend/migrations/0*.sql; do \
		echo "  -> $$f"; \
		PGPASSWORD=$${POSTGRES_PASSWORD:-payg_secure_pass_2026} psql -h $${POSTGRES_HOST:-localhost} -p $${POSTGRES_PORT:-5432} -U $${POSTGRES_USER:-payg_admin} -d $${POSTGRES_DB:-payg_enterprise} -v ON_ERROR_STOP=1 -f "$$f" || \
		docker exec -i payg_timescale_postgres psql -U payg_admin -d payg_enterprise -v ON_ERROR_STOP=1 < "$$f"; \
	done

test-vfs:
	@echo "Running VFS Unit and Atomic Concurrency Tests..."
	cd backend && $(GO_ENV) go test -v ./tests/unit/...

test-usecases:
	@echo "Running Usecases (Sizing Calculator & Nigerian Guardrails) Tests..."
	cd backend && $(GO_ENV) go test -v ./tests/...

test-backend:
	@echo "Running all backend tests..."
	cd backend && $(GO_ENV) go test -v ./...

test-forecasting:
	@echo "Running Python Intelligence Engine Forecasting Tests..."
	cd intelligence-engine && .venv/bin/pytest -v

test: test-vfs test-usecases test-forecasting

build:
	@echo "Building Go binaries..."
	mkdir -p backend/bin
	cd backend && $(GO_ENV) go build -o bin/api ./cmd/api
	cd backend && $(GO_ENV) go build -o bin/mqtt-gateway ./cmd/mqtt-gateway
	cd backend && $(GO_ENV) go build -o bin/cron-scheduler ./cmd/cron-scheduler
	@echo "Build complete. Artifacts in backend/bin/"

start:
	./start_all.sh

stop:
	./stop_all.sh

run-api:
	cd backend && $(GO_ENV) go run ./cmd/api

run-mqtt:
	cd backend && $(GO_ENV) go run ./cmd/mqtt-gateway

run-cron:
	cd backend && $(GO_ENV) go run ./cmd/cron-scheduler

run-python:
	cd intelligence-engine && PYTHONPATH=. .venv/bin/uvicorn app.main:app --host 0.0.0.0 --port 8000 --reload

clean:
	rm -rf backend/bin/
	rm -rf data/vfs/

