# CC-Bridge

[![GitHub release](https://img.shields.io/github/v/release/JillVernus/cc-bridge)](https://github.com/JillVernus/cc-bridge/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Docker Image](https://img.shields.io/badge/ghcr.io-jillvernus%2Fcc--bridge-blue?logo=docker)](https://github.com/JillVernus/cc-bridge/pkgs/container/cc-bridge)

> **Fork Notice**: This project is forked from [BenedictKing/claude-proxy v2.0.44](https://github.com/BenedictKing/claude-proxy/tree/v2.0.44) under MIT License.
>
> **Disclaimer**: This repository is developed for personal use. Features are added based on personal needs and may not be suitable for all use cases. Use at your own risk.

A multi-provider AI proxy server with Web UI, supporting OpenAI/Claude protocol conversion, load balancing, and unified API access.

## Quick Start

```bash
docker run -d \
  --name cc-bridge \
  -p 3000:3000 \
  -e PROXY_ACCESS_KEY=your-secret-key \
  -e CC_BRIDGE_ADMIN_USERNAME=admin \
  -e CC_BRIDGE_ADMIN_PASSWORD=change-this-password \
  -v $(pwd)/.config:/app/.config \
  ghcr.io/jillvernus/cc-bridge:latest
```

Then visit http://localhost:3000 and sign in with the portal admin account.

## Features

### Core Features
- **All-in-One**: Backend + Frontend in single container (replaces Nginx)
- **Quad API**: Claude Messages (`/v1/messages`) + Codex Responses (`/v1/responses`) + Gemini (`/v1/gemini`) + OpenAI Chat (`/v1/chat/completions`)
- **Protocol Conversion**: Auto-convert between Claude/OpenAI/Gemini formats
- **Multi-Provider**: OpenAI, Claude, Gemini, and compatible APIs
- **Smart Scheduling**: Priority routing, health checks, auto circuit-breaker
- **Load Balancing**: Round-robin, random, failover strategies
- **Hot Reload**: Config changes apply without restart

### New Features (vs Upstream)
- **Request Logs**: SQLite storage, usage stats by model/provider, date filters
- **Pricing System**: Base prices, provider/model multipliers, token-type pricing
- **UI Improvements**: Redesigned header, better channel orchestration, Claude/Codex icons

## Architecture

```
User → Backend:3000 →
     ├─ /               → Web UI (requires portal login)
     ├─ /api/auth/*     → Portal login/session APIs
     ├─ /api/*          → Portal APIs (requires portal session, except integration endpoints)
     ├─ /api/messages/channels/current → Current channel lookup (requires key)
     ├─ /api/logs/hooks/anthropic → Anthropic log hook (requires key)
     ├─ /v1/messages    → Claude Messages API (requires key)
     ├─ /v1/responses   → Codex Responses API (requires key)
     ├─ /v1/gemini/*    → Gemini API (requires key)
     ├─ /v1/chat/completions → OpenAI Chat API (requires key)
     └─ /health         → Health check (public)
```

## Installation

### Docker (Recommended)

**Pull from GHCR:**
```bash
# Latest version
docker pull ghcr.io/jillvernus/cc-bridge:latest

# Specific version
docker pull ghcr.io/jillvernus/cc-bridge:v1.0.1
```

**Run with docker-compose:**
```bash
git clone https://github.com/JillVernus/cc-bridge
cd cc-bridge
# Edit PROXY_ACCESS_KEY and CC_BRIDGE_ADMIN_* in docker-compose.yml
docker-compose up -d
```

**Supported architectures:** `linux/amd64`, `linux/arm64`

## Configuration

### Web UI (Recommended)
Visit http://localhost:3000 and sign in with the portal admin username/password.

### Environment Variables
See [ENVIRONMENT.md](ENVIRONMENT.md) for all options.

Key variables:
| Variable | Description | Default |
|----------|-------------|---------|
| `PROXY_ACCESS_KEY` | Access key for proxy and integration endpoints | (required) |
| `CC_BRIDGE_ADMIN_USERNAME` | Initial web portal admin username | (required on first startup) |
| `CC_BRIDGE_ADMIN_PASSWORD` | Initial web portal admin password | (required on first startup) |
| `CC_BRIDGE_ADMIN_RESET` | Reset bootstrap admin password from env on startup | `false` |
| `ENABLE_WEB_UI` | Enable Web UI | `true` |
| `LOG_LEVEL` | Log level (debug/info/warn/error) | `info` |

### Web Portal Authentication

The Web UI uses username/password portal sessions. `PROXY_ACCESS_KEY` no longer logs into the portal; it remains valid for proxy traffic (`/v1`, `/v1beta`, `/v1alpha`) and API-key-only integration endpoints.

On first startup, set both `CC_BRIDGE_ADMIN_USERNAME` and `CC_BRIDGE_ADMIN_PASSWORD` to create the bootstrap admin account. The quick-start and compose examples use `admin` as the username. Existing API keys and request logs are assigned to that admin during migration. Set `CC_BRIDGE_ADMIN_RESET=true` only when intentionally resetting the bootstrap admin password from `CC_BRIDGE_ADMIN_PASSWORD`.

Admins can manage portal users and all API-key pools. Normal users can create and manage keys only in their own pool, and their Logs/Report views are scoped to requests made by those keys. Admins can switch Logs/Report between all requests and admin-owned keys; channel details remain visible to admins and hidden from normal users.

SQLite and PostgreSQL deployments apply the web-auth schema migrations automatically at startup. For PostgreSQL production deployments, test migrations against a disposable copy before upgrading production data.

## API Usage

### Messages API (Claude format)

```bash
curl -X POST http://localhost:3000/v1/messages \
  -H "x-api-key: your-key" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "claude-3-5-sonnet-20241022",
    "max_tokens": 100,
    "messages": [{"role": "user", "content": "Hello!"}]
  }'
```

### Responses API (Codex format)

```bash
curl -X POST http://localhost:3000/v1/responses \
  -H "x-api-key: your-key" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-5",
    "max_tokens": 100,
    "input": "Hello!"
  }'
```

### Streaming

Add `"stream": true` to the request body.

### Multi-turn Conversations (Responses API)

Use `previous_response_id` from the response to continue conversations.

## Troubleshooting

| Issue | Solution |
|-------|----------|
| Portal login failed | Check the portal username/password and whether the user is active |
| Proxy/API auth failed | Check `PROXY_ACCESS_KEY` or the cc-bridge API key used by the client |
| Container won't start | Run `docker-compose logs cc-bridge` |
| Frontend 404 | Ensure `ENABLE_WEB_UI=true`, rebuild if needed |
| Port conflict | Check `lsof -i :3000` |

**Reset configuration:**
```bash
docker-compose down
rm -rf .config/*
docker-compose up -d
```

## Documentation

| Document | Description |
|----------|-------------|
| [ARCHITECTURE.md](ARCHITECTURE.md) | Technical design, patterns, data flow |
| [ENVIRONMENT.md](ENVIRONMENT.md) | Environment variables reference |
| [DEVELOPMENT.md](DEVELOPMENT.md) | Development workflow, debugging |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Contribution guidelines |
| [CHANGELOG.md](CHANGELOG.md) | Version history |
| [RELEASE.md](RELEASE.md) | Release process |

## License

MIT License - see [LICENSE](LICENSE)

## Acknowledgments

- [BenedictKing/claude-proxy](https://github.com/BenedictKing/claude-proxy) - Upstream project
- [Anthropic](https://www.anthropic.com/) - Claude API
- [OpenAI](https://openai.com/) - GPT API
