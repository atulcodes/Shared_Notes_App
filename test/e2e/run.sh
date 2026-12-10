#!/usr/bin/env sh
# Runs the end-to-end collaboration test in a throwaway Node container against
# a server on the host (start it first: docker compose up -d --build).
# collab.js imports "/vendor/yjs.mjs" (a browser path), so the web client is
# mounted at / inside the container.
set -eu
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
docker run --rm --add-host=host.docker.internal:host-gateway \
  -e BASE_URL="${BASE_URL:-http://host.docker.internal:8080}" \
  -v "$ROOT/web/static/collab.js:/collab.js:ro" \
  -v "$ROOT/web/static/vendor:/vendor:ro" \
  -v "$ROOT/test/e2e/collab.e2e.mjs:/test.mjs:ro" \
  node:22-alpine node /test.mjs
