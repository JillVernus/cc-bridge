# Makefile for CC-Bridge Go Backend

BINARY_NAME=cc-bridge
MAIN_PATH=.
BUILD_DIR=../dist
AIR_VERSION=v1.52.0
VERSION=$(shell cat ../VERSION 2>/dev/null || echo "v0.0.0-dev")
BUILD_TIME=$(shell date -u '+%Y-%m-%d_%H:%M:%S')
GIT_COMMIT=$(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
LDFLAGS=-X main.Version=$(VERSION) -X main.BuildTime=$(BUILD_TIME) -X main.GitCommit=$(GIT_COMMIT)

GREEN=\033[0;32m
YELLOW=\033[0;33m
NC=\033[0m # No Color

.PHONY: help dev build run clean install-air test copy-frontend build-dbmigrate vulncheck

help:
	@echo "$(GREEN)CC-Bridge Go Backend - Available commands:$(NC)"
	@echo ""
	@echo "$(YELLOW)Development commands:$(NC)"
	@echo "  make dev          - Run development server with hot reload"
	@echo "  make install-air  - Install Air hot reload tool"
	@echo ""
	@echo "$(YELLOW)Build commands:$(NC)"
	@echo "  make build        - Build versioned Go binary"
	@echo "  make run          - Run Go service with embedded frontend assets"
	@echo "  make copy-frontend- Copy frontend build output"
	@echo "  make clean        - Clean build files"
	@echo ""
	@echo "$(YELLOW)Test commands:$(NC)"
	@echo "  make test         - Run tests"
	@echo "  make test-cover   - Run tests with coverage"
	@echo "  make vulncheck    - Scan for known Go vulnerabilities (requires embedded frontend)"

install-air:
	@echo "$(GREEN)Installing Air hot reload tool...$(NC)"
	@go install github.com/air-verse/air@latest
	@echo "$(GREEN)✅ Air installed!$(NC)"
	@echo "Usage: make dev"

dev:
	@if ! command -v air &> /dev/null; then \
		echo "$(YELLOW)⚠️  Air not found, installing...$(NC)"; \
		$(MAKE) install-air; \
	fi
	@echo "$(GREEN)🚀 Starting development server with hot reload$(NC)"
	@echo "$(YELLOW)📝 Watching file changes: *.go, *.yaml, *.toml, *.env$(NC)"
	@echo "$(YELLOW)🔄 Changes restart automatically...$(NC)"
	@echo ""
	@air

dev-with-env:
	@echo "$(GREEN)🚀 Starting development server with ENV_MODE=development$(NC)"
	@ENV_MODE=development air

build:
	@echo "$(GREEN)📦 Building versioned Go binary...$(NC)"
	@go build -ldflags="$(LDFLAGS) -s -w" -o $(BUILD_DIR)/$(BINARY_NAME) $(MAIN_PATH)
	@echo "$(GREEN)✅ Build complete: $(BUILD_DIR)/$(BINARY_NAME)$(NC)"

build-dbmigrate:
	@echo "$(GREEN)📦 Building database migration tool...$(NC)"
	@go build -ldflags="-s -w" -o $(BUILD_DIR)/dbmigrate ./cmd/dbmigrate
	@echo "$(GREEN)✅ Build complete: $(BUILD_DIR)/dbmigrate$(NC)"

build-local:
	@echo "$(GREEN)📦 Building local Go binary...$(NC)"
	@go build -o $(BINARY_NAME) $(MAIN_PATH)
	@echo "$(GREEN)✅ Build complete: ./$(BINARY_NAME)$(NC)"

run: copy-frontend
	@echo "$(GREEN)▶️  Running Go service...$(NC)"
	@go run -ldflags="$(LDFLAGS)" $(MAIN_PATH)

test:
	@echo "$(GREEN)🧪 Running tests...$(NC)"
	@go test -v ./...

vulncheck:
	go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...

test-cover:
	@echo "$(GREEN)🧪 Running tests with coverage...$(NC)"
	@go test -v -cover -coverprofile=coverage.out ./...
	@go tool cover -html=coverage.out -o coverage.html
	@echo "$(GREEN)✅ Coverage report generated: coverage.html$(NC)"

clean:
	@echo "$(YELLOW)🧹 Clean build files...$(NC)"
	@rm -rf tmp/
	@rm -rf frontend/dist/
	@rm -f $(BINARY_NAME)
	@rm -f $(BUILD_DIR)/$(BINARY_NAME)
	@rm -f coverage.out coverage.html
	@rm -f build-errors.log
	@echo "$(GREEN)✅ Clean complete$(NC)"

copy-frontend:
	@echo "$(GREEN)📦 Copying frontend assets...$(NC)"
	@rm -rf frontend/dist
	@mkdir -p frontend/dist
	@if [ -d "../frontend/dist" ]; then \
		cp -r ../frontend/dist/* frontend/dist/; \
		echo "$(GREEN)✅ Frontend assets copied$(NC)"; \
	else \
		echo "$(YELLOW)⚠️  Frontend build output not found. Run: cd ../frontend && bun run build$(NC)"; \
	fi

fmt:
	@echo "$(GREEN)🎨 Formatting code...$(NC)"
	@go fmt ./...
	@echo "$(GREEN)✅ Formatting complete$(NC)"

lint:
	@echo "$(GREEN)🔍 Checking code...$(NC)"
	@if ! command -v golangci-lint &> /dev/null; then \
		echo "$(YELLOW)Installing golangci-lint...$(NC)"; \
		go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest; \
	fi
	@golangci-lint run

deps:
	@echo "$(GREEN)📚 Updating dependencies...$(NC)"
	@go mod tidy
	@go mod download
	@echo "$(GREEN)✅ Dependencies updated$(NC)"

deps-tree:
	@echo "$(GREEN)🌳 Dependency tree:$(NC)"
	@go mod graph

install-tools: install-air
	@echo "$(GREEN)🔧 Installing development tools...$(NC)"
	@go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest
	@echo "$(GREEN)✅ All tools installed$(NC)"
