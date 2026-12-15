# Security policy

## Supported versions

Only the latest release gets security fixes.

## Reporting a vulnerability

Please report it **privately** through GitHub:
[Report a vulnerability](https://github.com/ZeroCode0c/moonshell/security/advisories/new)
(Security → Advisories). Don't open a public issue.

Include what you found, how to reproduce it and its impact. You'll get an answer within a
week; once a fix is released you'll be credited in the advisory unless you prefer not to.

## Security model

moonshell runs shell commands **as you**, so whoever can talk to its daemon can run
commands as you. Keep this in mind:

- **Local socket.** The daemon listens on `~/.cache/moonshell/daemon.sock`, created with
  mode `0600` inside a `0700` directory: only your user can connect.
- **sudo.** When you authenticate sudo from the TUI, the daemon keeps the password **in
  memory** (never on disk) while the sudo session is valid, so `sudo` inside tasks can get
  it through `SUDO_ASKPASS`. It is only handed out over the local socket, never over TCP.
- **Remote hosts (experimental).** `moonshell daemon --tcp-port N` refuses to start without
  a token. The TCP link is **not encrypted**: the token and all traffic travel in clear
  text. Only use it on a trusted network or inside a VPN/SSH tunnel, and never expose the
  port to the internet.
- **Task logs** may contain whatever your commands print; they are stored under
  `~/.cache/moonshell/logs/`.
