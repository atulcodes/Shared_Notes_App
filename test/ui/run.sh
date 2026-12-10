#!/usr/bin/env sh
# Browser end-to-end test in a throwaway Playwright container (Chromium).
# Start the stack first:  docker compose up -d --build
set -eu
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
PW_VERSION=1.65.2
docker run --rm --add-host=host.docker.internal:host-gateway --ipc=host \
  -e BASE_URL="${BASE_URL:-http://host.docker.internal:8080}" \
  -e MAILPIT_URL="${MAILPIT_URL:-http://host.docker.internal:8025}" \
  -v "$ROOT/test/ui/ui.e2e.mjs:/src/ui.e2e.mjs:ro" \
  "mcr.microsoft.com/playwright:v${PW_VERSION}-noble" \
  sh -c "mkdir -p /tmp/ui && cd /tmp/ui && cp /src/ui.e2e.mjs . && npm init -y >/dev/null && npm i --silent --no-audit --no-fund playwright@${PW_VERSION} && node ui.e2e.mjs"
