#!/bin/bash


set -e

VERSION=$(cat ../VERSION 2>/dev/null || echo "v0.0.0-dev")
BUILD_TIME=$(date -u '+%Y-%m-%d_%H:%M:%S_UTC')
GIT_COMMIT=$(git rev-parse --short HEAD 2>/dev/null || echo "unknown")

LDFLAGS="-X main.Version=${VERSION} -X main.BuildTime=${BUILD_TIME} -X main.GitCommit=${GIT_COMMIT}"

echo "🚀 Building CC-Bridge Go binaries..."
echo "📌 Version: ${VERSION}"
echo "🕐 Build time: ${BUILD_TIME}"
echo "🔖 Git commit: ${GIT_COMMIT}"
echo ""

if [ ! -d "../frontend/dist" ]; then
    echo "❌ Frontend build output not found. Run:"
    echo "   cd ../frontend && bun run build"
    exit 1
fi

echo "📦 Copying frontend assets..."
rm -rf frontend/dist
mkdir -p frontend/dist
cp -r ../frontend/dist/* frontend/dist/

echo "📥 Downloading Go dependencies..."
go mod download
go mod tidy

mkdir -p dist

echo "🔨 Building binaries..."

# Linux
echo "  - Building Linux (amd64)..."
GOOS=linux GOARCH=amd64 go build -ldflags "${LDFLAGS}" -o dist/cc-bridge-linux-amd64 .

# Linux ARM64
echo "  - Building Linux (arm64)..."
GOOS=linux GOARCH=arm64 go build -ldflags "${LDFLAGS}" -o dist/cc-bridge-linux-arm64 .

# macOS
echo "  - Building macOS (amd64)..."
GOOS=darwin GOARCH=amd64 go build -ldflags "${LDFLAGS}" -o dist/cc-bridge-darwin-amd64 .

# macOS ARM64 (M1/M2)
echo "  - Building macOS (arm64)..."
GOOS=darwin GOARCH=arm64 go build -ldflags "${LDFLAGS}" -o dist/cc-bridge-darwin-arm64 .

# Windows
echo "  - Building Windows (amd64)..."
GOOS=windows GOARCH=amd64 go build -ldflags "${LDFLAGS}" -o dist/cc-bridge-windows-amd64.exe .

echo ""
echo "✅ Build complete!"
echo ""
echo "📁 Build outputs are in dist/:"
ls -lh dist/

echo ""
echo "💡 Usage:"
echo "  1. Copy the binary for your platform to the target machine"
echo "  2. Configure .env"
echo "  3. Run: ./cc-bridge-linux-amd64"
echo ""
echo "📌 Version: ${VERSION}"
