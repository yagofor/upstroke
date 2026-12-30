# Architecture

Upstroke is one Windows program written in Go, plus the FL Studio MCP server in `mcp/`.
Nothing else has to be installed except the model tools that the user picks.

```
 page (WebView2) ── messages ── app ── starts ── claude / codex / agy
                                 │                      │ MCP (stdio)
                                 │                 upstroke bridge
                                 │                      │ private pipe + token
                                 └────── gate ──────────┘
                                          │ MCP (stdio), one process
                                    upstroke-mcp ── FL Studio
```

| Package | Job |
| --- | --- |
| `internal/brand` | The name, the repository, the update keys. Nothing else spells them out. |
| `internal/provider` | One adapter for each tool: status, models, limits, sign-in, sessions. |
| `internal/gate` | The only way to FL Studio. Applies the mode and asks the user. |
| `internal/chat` | Conversations, teams, history. |
| `internal/settings` | The user's choices, checked on every change. |
| `internal/update` | Release manifest, download, versions, rollback. |
| `internal/install` | Setup, removal, and installing the vendors' tools. |
| `internal/window` | The button on FL Studio and the chat window. |
| `internal/api` | Every method that the page can call. See [ui-api.md](ui-api.md). |
| `internal/core` | Puts the parts together for `cmd/app` and `cmd/devhost`. |

## Models are never listed by hand

Each adapter asks the installed tool: `claude` in its initialize answer, `codex app-server` with
`model/list`, `agy models`. A new model appears without an update of this app.

## Teams

The first member of a team talks to the user. It gets one extra tool, `ask_teammate`, which runs
another member with its own session. Members marked `lookOnly` cannot change the project.
A turn can hand out work 12 times at most.

## Inside FL Studio

Nothing is injected into FL Studio. The button is a small window that follows FL Studio's main
window (found by its class name) through Windows' accessibility events. It stays above FL Studio
and below any other program that the user brings to the front.

## Versions

```
%LOCALAPPDATA%\Programs\upstroke\upstroke.exe      launcher, the target of shortcuts
%LOCALAPPDATA%\Programs\upstroke\slots.json        which version starts
%LOCALAPPDATA%\Programs\upstroke\versions\1.2.3\   one folder for each version
%LOCALAPPDATA%\upstroke\data\                      settings, conversations, local log
```

The setup file is the app itself with the release package appended. A new version is on trial until
its page has drawn itself. If it does not start twice, the launcher returns to the previous version.

## Working on it

```
go build -o bin/upstroke-mcp ./cmd/devstudio   # a pretend project
go run ./cmd/devhost -version bin              # the page in a browser, on any system
go test ./...
./build.sh 1.2.3                               # package and setup file, from any system
```

`REAL_CLAUDE` and `REAL_CODEX` can name programs for the tests that run the real tools against a
pretend model service. They need no account.
