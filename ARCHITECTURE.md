# Architecture and Design

CC-Bridge is a Go backend with an embedded Vue 3 administration UI. It proxies multiple AI provider protocols through a single service and stores runtime state in the configured database.

## Structure

- `backend-go/`: Gin server, provider adapters, protocol converters, schedulers, middleware, config, pricing, quotas, and request logs.
- `frontend/`: Vue 3, Vuetify, Vite, and the web management UI.
- `docs/`: design notes, implementation plans, and issue writeups.
- `.config/`: local runtime configuration and database files.

## Backend

The backend exposes health checks, admin APIs, and proxy APIs for Claude Messages, OpenAI Responses, Gemini, and OpenAI Chat Completions. Provider and converter packages keep protocol-specific logic out of handlers where possible. The scheduler coordinates channel priority, health, failover, circuit-breaker state, quotas, and trace affinity.

## Frontend

The frontend is an English-only Vue application. It uses Vuetify for controls, ApexCharts for reporting, and API service helpers in `frontend/src/services/api.ts`. The Go binary embeds the production frontend assets.

## Runtime State

Runtime state belongs in the database. JSON files are reserved for static local configuration such as `.config/config.json` and model aliases.
