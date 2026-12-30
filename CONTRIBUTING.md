# Contributing

Bug reports and ideas are welcome as issues. For a larger change, open an issue first, so that we
can agree on it before you spend time.

- [docs/architecture.md](docs/architecture.md) explains the parts and how to run the app without
  Windows or FL Studio. [mcp/README.md](mcp/README.md) covers the FL Studio side.
- Read the rules in [docs/security.md](docs/security.md). A change that lets a model reach more than
  FL Studio, opens a port, sends data anywhere or weakens the update check will not be accepted.
- Run `gofmt -l .`, `go vet ./...` and `go test ./...`, in the main folder and in `mcp/`. After a
  change to the page, run `node tests/ui/shots.js` too (needs Playwright).
- Every text that people read exists in English and Turkish, in `ui/words.js`.
- After a new dependency, run `tools/notices.sh`. Its license has to allow use in an MIT project.

By contributing you agree that your work is published under the [MIT license](LICENSE).
