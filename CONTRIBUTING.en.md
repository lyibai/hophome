# Contributing

[中文](CONTRIBUTING.md)

Issues and pull requests are welcome, especially:

- results from real Windows and Mac computers, iPhones, iPads, Safari and Firefox
- measured latency of the three kinds of route between regions; give rough locations and network types, not IP addresses
- reviews of the encryption and session code
- a relay; see [Share a relay](docs/RELAY.en.md)

Before you send code:

- Run `gofmt`, `go vet ./...`, `go test -race ./...`, `node test/say.mjs`, `node test/roster.mjs`, `node test/hop.mjs` and `node test/e2e.mjs`.
- `internal/e2e`, `internal/link` and `internal/roster` have browser counterparts in `web/e2e.js`, `web/session.js` and `web/roster.js`. Change both.
- Source strings are Chinese; add the English in `internal/say/en.go` or `web/en.js`.
- New dependencies must be MIT, BSD, ISC or Apache-2.0. Update `THIRD_PARTY.md` and `THIRD_PARTY_LICENSES.txt`.
- Never commit keys, passwords, real domains or IP addresses.
- Contributions are released under AGPL-3.0.

Report security problems privately, through "Report a vulnerability" on the repository's Security page.
