#!/usr/bin/env bash
set -euo pipefail

http_url="http://127.0.0.1:${COWATCH_DEV_PORT:-9090}"
ws_url="ws://127.0.0.1:${COWATCH_DEV_PORT:-9090}"
auth_header="Authorization: Bearer local-dev-token"

usage() {
  printf 'Usage: %s seed <test-db> | create [name] | join <room-id>\n' "$0" >&2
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
    [[ $# -le 2 ]] || usage
    jq -nc --arg name "${2:-Test room}" '{name: $name}' |
      curl -sS --fail-with-body -H "$auth_header" -H 'Content-Type: application/json' --data-binary @- "$http_url/api/rooms" |
      jq
    ;;
  join)
    [[ $# -eq 2 ]] || usage
   exec npx --yes wscat -c "$ws_url/api/rooms/$2/connect" -s cowatch.v1.json -H "$auth_header"
    ;;
  *)
    usage
    ;;
esac
