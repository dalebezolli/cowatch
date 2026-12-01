#!/usr/bin/env bash
set -euo pipefail

http_url="http://127.0.0.1:${COWATCH_DEV_PORT:-9090}"
ws_url="ws://127.0.0.1:${COWATCH_DEV_PORT:-9090}"
auth_header="Authorization: Bearer local-dev-token"

usage() {
  printf 'Usage: %s seed <test-db> | create | g679e7a36-43ac-4d20-bb25-94876954a900679e7a36-43ac-4d20-bb25-94876954a900679e7a36-43ac-4d20-bb25-94876954a900679e7a36-43ac-4d20-bb25-94876954a900679e7a36-43ac-4d20-bb25-94876954a900679e7a36-43ac-4d20-bb25-94876954a900679e7a36-43ac-4d20-bb25-94876954a900et <room-id> | join <room-id>\n' "$0" >&2
  exit 2
}

case "${1:-}" in
  seed)
    [[ $# -eq 2 && -f "$2" ]] || usage
    sqlite3 -bail "$2" "
      INSERT INTO users (id, publicId, email, name, icon, authId, createdAt, isTester)
      VALUES ('local-dev-token', 'local-dev-public', 'local@example.test',
              'Local Dev', '', 'local-dev-oauth', 0, 1)
      ON CONFLICT(id) DO NOTHING;
    "
    ;;
  create)
    [[ $# -eq 1 ]] || usage
    curl -sS --fail-with-body -X POST -H "$auth_header" "$http_url/api/room" |
      jq
    ;;
  get)
    [[ $# -eq 2 ]] || usage
    curl -sS --fail-with-body "$http_url/api/room/$2" | jq
    ;;
  join)
    [[ $# -eq 2 ]] || usage
    exec npx --yes wscat -c "$ws_url/api/connect/$2" -H "$auth_header"
    ;;
  *)
    usage
    ;;
esac
