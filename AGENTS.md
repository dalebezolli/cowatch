# AGENTS.md

## Project overview

- `server/` contains the Go backend. `extension/` contains the TypeScript/React YouTube browser extension. `site/` contains the Next.js landing page of cowatch.
- See [Current implementation](docs/X.CURRENT_IMPLEMENTATION.md) for existing behavior and [Protocol](docs/2.PROTOCOL.md) for the redesign.

## Setup and checks

Run commands from the indicated directory.

| Directory | Commands |
| --- | --- |
| `server/` | `go test ./...` |
| `extension/` | `npm ci`, configure local values using `.env.template`, then `mkdir -p dist/firefox dist/chrome && npm run build` |
| `site/` | `npm ci`, then `npm run build` |

## Working conventions

- Keep replies and writeups exceptionally concise & precise. Lead with the answer and include only the detail needed to understand, decide, or act.
- Ask for clarification when intent or a design rule is unclear. Record only confirmed decisions as requirements.
- Keep changes small and focused on one reviewable outcome.
- Follow the local conventions in the code you touch and keep unrelated cleanup out of the diff.
- Run the checks relevant to the change and report any you could not run.
- No comments unless necessary. Make the code clearer instead.
- The code must be human-readable. This means clearer names, more vertical space and statement grouping through spacing, etc.
- Name conditions and compared strings: `const isJumping = player.state === playerStates.jumping`, not `player.state === 'jumping'` inline.
- Name every number other than 0, 1 and -1: `const maxHealth = 100`, not a bare `100`.
