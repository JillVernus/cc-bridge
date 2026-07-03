# CC-Bridge Makefile

GREEN=\033[0;32m
YELLOW=\033[0;33m
NC=\033[0m

.PHONY: help dev run build clean frontend-dev frontend-build embed-frontend sync-version

help:
	@echo "$(GREEN)CC-Bridge - Available commands:$(NC)"
	@echo ""
	@echo "$(YELLOW)Development:$(NC)"
	@echo "  make dev            - Run Go hot reload and frontend dev servers"
	@echo "  make run            - Build frontend assets and run the Go service"
	@echo "  make frontend-dev   - Run the frontend development server"
	@echo ""
	@echo "$(YELLOW)Build:$(NC)"
	@echo "  make build          - Build frontend assets and Go binary"
	@echo "  make frontend-build - Build frontend assets"
	@echo "  make clean          - Clean build files"
	@echo ""
	@echo "$(YELLOW)Version:$(NC)"
	@echo "  make sync-version   - Sync VERSION into frontend/package.json"

dev:
	@echo "$(GREEN)🚀 Starting development servers...$(NC)"
	@cd frontend && bun run dev &
	@cd backend-go && $(MAKE) dev

run: embed-frontend
	@cd backend-go && $(MAKE) run

build: embed-frontend
	@cd backend-go && $(MAKE) build

# Sync VERSION to frontend/package.json
sync-version:
	@echo "$(GREEN)🔄 Syncing version...$(NC)"
	@VERSION=$$(cat VERSION | tr -d 'v' | tr -d '\n'); \
	if [ -f frontend/package.json ]; then \
		sed -i.bak 's/"version": "[^"]*"/"version": "'$$VERSION'"/' frontend/package.json && \
		rm -f frontend/package.json.bak && \
		echo "$(GREEN)✅ frontend/package.json version set to $$VERSION$(NC)"; \
	fi

embed-frontend: sync-version
	@echo "$(GREEN)📦 Building frontend assets...$(NC)"
	@cd frontend && bun run build
	@echo "$(GREEN)📋 Copying frontend assets for Go embed...$(NC)"
	@rm -rf backend-go/frontend/dist
	@mkdir -p backend-go/frontend/dist
	@cp -r frontend/dist/* backend-go/frontend/dist/

clean:
	@cd backend-go && $(MAKE) clean
	@rm -rf frontend/dist

frontend-dev:
	@cd frontend && bun run dev

frontend-build: sync-version
	@cd frontend && bun run build
