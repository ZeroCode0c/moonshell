# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

First public version.

### Added

- TUI to queue, chain (DAG with `after:N`) and watch shell commands, with progress,
  speed and ETA from `/proc/<pid>/io` and the `progress` tool.
- Background daemon over a Unix socket: tasks keep running when the TUI closes.
- Pause/resume, cancel, reset, reorder, duplicate, worker pool resizing.
- Live per-task logs through a real pty, pre-flight validation, templates, DAG view.
- sudo support from the TUI (in-memory password + `SUDO_ASKPASS` helper).
- Multilingual interface (English and Spanish) with JSON catalogs in `i18n/`,
  first-run language question, `moonshell lang`, `MOONSHELL_LANG` and `--no-lang-prompt`.
- `moonshell version` and `moonshell help`.
- Experimental remote hosts (hub-and-spoke over TCP with a token, install over SSH).

- `flake.nix`: Nix package (runs the whole test suite).

### Security

- The daemon socket is created `0600` and the data directory `0700`, regardless of umask.
- `moonshell daemon --tcp-port` refuses to start without a token; tokens are compared in
  constant time and generated with `crypto/rand`.
- The cached sudo password (askpass) is never served over TCP.

[Unreleased]: https://github.com/ZeroCode0c/moonshell/commits/main
