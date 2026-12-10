FROM oven/bun:alpine AS bun-runtime

FROM golang:1.27.4-alpine AS builder

ARG VERSION=v0.0.0-dev

WORKDIR /src

RUN apk add --no-cache git make libstdc++ libgcc

COPY --from=bun-runtime /usr/local/bin/bun /usr/local/bin/bun
COPY --from=bun-runtime /usr/local/bin/bunx /usr/local/bin/bunx

ENV PATH="/usr/local/bin:${PATH}"

COPY Makefile VERSION ./
COPY frontend/ ./frontend/
COPY backend-go/ ./backend-go/

RUN if [ "$VERSION" != "v0.0.0-dev" ]; then echo "$VERSION" > VERSION; fi

RUN cd frontend && bun install --frozen-lockfile

RUN cd backend-go && go mod tidy && go mod download

RUN make build

RUN cd backend-go && go build -ldflags="-s -w" -o ../dist/dbmigrate ./cmd/dbmigrate

RUN cd backend-go && go version && make vulncheck

FROM alpine:latest AS runtime

WORKDIR /app

RUN apk --no-cache add ca-certificates tzdata

COPY --from=builder /src/dist/cc-bridge /app/cc-bridge
COPY --from=builder /src/dist/dbmigrate /app/dbmigrate
COPY backend-go/internal/invoice/template.html /app/invoice/invoice-template.html
COPY backend-go/internal/invoice/assets/stamp.png /app/invoice/assets/image1.png
COPY backend-go/internal/invoice/assets/logo.png /app/invoice/assets/image2.png

RUN mkdir -p /app/.config/backups /app/logs

ENV TZ=Asia/Shanghai
ENV INVOICE_TEMPLATE_DIR=/app/invoice

EXPOSE 3000

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider http://localhost:3000/health || exit 1

CMD ["/app/cc-bridge"]
