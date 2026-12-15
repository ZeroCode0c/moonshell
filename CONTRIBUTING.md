# Contributing to moonshell

Thanks for helping! Issues and pull requests are welcome in **English or Spanish**.

## Before you start

- For anything bigger than a small fix, open an issue first so we can agree on the
  approach.
- Security problems: **don't** open a public issue, see [SECURITY.md](SECURITY.md).

## Development setup

You need Linux and Go (the version in `go.mod` or newer).

```bash
git clone https://github.com/ZeroCode0c/moonshell && cd moonshell
make check     # gofmt + go vet + tests with -race: the same as CI
make build     # ./moonshell
./moonshell
```

To try changes without touching your real tasks, point the cache and config somewhere
else (keep the path short: Unix socket paths are limited to 108 bytes):

```bash
XDG_CACHE_HOME=/tmp/ms-cache XDG_CONFIG_HOME=/tmp/ms-config ./moonshell
```

`moonshell daemon --debug` writes a detailed log to `$XDG_CACHE_HOME/moonshell/daemon.log`.

## Guidelines

- **Format and vet:** `gofmt` and `go vet` must be clean (`make check`).
- **Tests:** add or update tests for behaviour changes. Bugs get a regression test.
- **User-facing text** always goes through `i18n.T("key", "var", value…)`, with the key
  added to **every** `i18n/*.json` (`go test ./i18n` checks this). Machine-readable
  output and the daemon protocol stay in English.
- **Docs:** update `README.md` **and** `README.es.md` when behaviour changes, and add a
  line to the `Unreleased` section of [CHANGELOG.md](CHANGELOG.md).
- **Screenshots:** if the UI changes visibly, run `make screenshots`.
- **Commits:** small and focused, with a clear message; the
  [Conventional Commits](https://www.conventionalcommits.org/) style (`feat:`, `fix:`,
  `docs:`…) is preferred because the release notes are built from it.

## Nix

`flake.nix` builds the package and runs every test. When `go.mod`/`go.sum` change, update
`vendorHash`: set it to `pkgs.lib.fakeHash`, run `nix build`, and paste the hash it reports.

## Releases

Maintainers tag `vX.Y.Z` on `main`; the `release` workflow runs the tests and publishes
binaries with [GoReleaser](https://goreleaser.com). Versions follow
[Semantic Versioning](https://semver.org/).

By contributing you agree that your work is released under the [MIT License](LICENSE) and
to follow the [Code of Conduct](CODE_OF_CONDUCT.md).
