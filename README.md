# moonshell

**English** · [Español](README.es.md)

[![ci](https://github.com/ZeroCode0c/moonshell/actions/workflows/ci.yml/badge.svg)](https://github.com/ZeroCode0c/moonshell/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/ZeroCode0c/moonshell.svg)](https://pkg.go.dev/github.com/ZeroCode0c/moonshell)
![Linux](https://img.shields.io/badge/platform-linux-blue)
[![MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)

**A terminal UI to queue, chain and watch long shell commands — with real progress bars,
speed and ETA for programs that never print any.** Tasks run in a background daemon, so
you can close the TUI, come back later, and everything is still going.

![moonshell: three tasks running with progress, speed and ETA; one blocked on a dependency, one queued and one draft](docs/img/en/main.png)

- **Progress for any command.** moonshell reads `/proc/<pid>/io` (and the `progress`
  tool for coreutils when installed) to show percentage, bytes, speed and ETA for
  `cp`, `dd`, `rsync`, `gzip`, `pv`, pipelines… without changing them.
- **Dependencies (DAG).** `gzip big.tar after:2` waits for task #2. Write a whole
  pipeline as drafts, then launch it with one key.
- **Real control.** Pause/resume (SIGSTOP/SIGCONT to the whole process group), cancel,
  reset, reorder the queue and resize the worker pool at runtime.
- **Survives the TUI.** A daemon owns the tasks; quit with `q` and they keep running.
- **Live logs.** Split-view log per task, through a real pty: programs keep their colors
  and progress redraws.
- **Pre-flight checks.** Before running it warns about syntax errors, unknown commands,
  missing paths or variables and two tasks writing the same file.
- **Your shell, your aliases.** Tasks run in your login shell (`-i -l`), so aliases,
  functions and PATH tweaks just work. `sudo` inside tasks works after authenticating
  once from the TUI.
- **Templates** for commands you run often, and an **English/Spanish** interface.

## What it looks like

<table>
<tr>
<td width="50%"><img src="docs/img/en/log.png" alt="Split view with the live log of a running task"/></td>
<td width="50%"><img src="docs/img/en/dag.png" alt="DAG view: tasks grouped by dependency chains"/></td>
</tr>
<tr>
<td><b>Live log.</b> <code>l</code> opens the selected task's output next to the queue.</td>
<td><b>DAG view.</b> <code>g</code> shows how tasks depend on each other.</td>
</tr>
<tr>
<td colspan="2"><img src="docs/img/en/menu.png" alt="The ? menu listing every action available for the selected task"/></td>
</tr>
<tr>
<td colspan="2"><b>One menu for everything.</b> <code>?</code> lists every action that applies right now, with its key.</td>
</tr>
</table>

<sub>Screenshots of the real binary with demo data; regenerate them with
<code>make screenshots</code> (needs tmux and Chromium).</sub>

## Install

moonshell runs on **Linux** (progress tracking relies on `/proc`).

**Pre-built binary** (amd64, arm64, armv7) from the
[releases page](https://github.com/ZeroCode0c/moonshell/releases):

```bash
tar xzf moonshell_*_linux_amd64.tar.gz
install -Dm755 moonshell ~/.local/bin/moonshell
```

**With Go** (1.22+):

```bash
go install github.com/ZeroCode0c/moonshell/cmd/moonshell@latest
```

**With Nix** (flake):

```bash
nix run github:ZeroCode0c/moonshell
# or: inputs.moonshell.url = "github:ZeroCode0c/moonshell";
#     and install moonshell.packages.${system}.default
```

**From source:**

```bash
git clone https://github.com/ZeroCode0c/moonshell && cd moonshell
make install            # static binary into ~/.local/bin (PREFIX=… to change)
```

Optional: [`progress`](https://github.com/Xfennec/progress) for more accurate coreutils
progress, and `wl-copy` (Wayland) to copy logs to the clipboard.

## Usage

```bash
moonshell                # open the TUI (starts the daemon if it isn't running)
```

Press `a`, type a command and Enter: it is added as a **draft**. Press `r` to run it,
or add several and press `R` to run all drafts. Append `after:N` (or `after:1,3`) to make
a task wait for others.

| Key | Action |
|---|---|
| `↑`/`k` `↓`/`j` | Move the cursor |
| `K` / `J` | Move the task up / down in the queue |
| `a` | Add a task (draft) |
| `r` / `R` | Run the selected draft / all drafts |
| `p` | Pause / resume |
| `x` | Cancel (the task stays, `b` resets it to draft) |
| `m` | Edit: command, working directory, dependencies, host |
| `A` | Dependency editor (cycles are prevented) |
| `y` / `d` | Duplicate / delete |
| `l` | Toggle the log pane (`<` `>` scroll it) |
| `c` | Copy the log to the clipboard |
| `e` | Show the full error of a failed task |
| `g` | DAG view |
| `T` / `t` / `M` | Save as template / use a template / manage templates |
| `P` | Worker pool size |
| `S` | Authenticate sudo (shown only when needed) |
| `D` | Daemon / system event log |
| `?` | Menu with every action available now |
| `q` / `Q` | Quit the TUI (daemon keeps running) / quit and stop the daemon |

Other commands:

```bash
moonshell daemon [--debug]   # run the daemon in the foreground
moonshell lang [CODE]        # show or change the language (--reset to forget it)
moonshell version
moonshell help
```

### Files

| Path | Contents |
|---|---|
| `~/.cache/moonshell/state.json` | Tasks, templates, hosts and pool size |
| `~/.cache/moonshell/logs/` | Output of every task |
| `~/.cache/moonshell/daemon.sock` | The daemon's Unix socket (mode 0600) |
| `~/.cache/moonshell/daemon.log` | Debug log (only with `--debug`) |
| `~/.config/moonshell/config.json` | Saved language |

`~/.cache` and `~/.config` follow `XDG_CACHE_HOME` and `XDG_CONFIG_HOME`.

### Remote hosts (experimental)

The daemon can also act as a hub that forwards tasks to moonshell daemons on other
machines (`H` in the TUI, installed over SSH). **This is not working end-to-end yet**, the
TCP link has no encryption (only a shared token), and it is off unless you add a host.
See [docs/design.es.md](docs/design.es.md) for the current status.

## Environment variables

| Variable | Use |
|---|---|
| `MOONSHELL_LANG` | Interface language for this run (`en`, `es`…); overrides the saved one |
| `MOONSHELL_TOKEN` | Token for `moonshell daemon --tcp-port` (instead of `--token`, so it doesn't show in `ps`) |
| `XDG_CACHE_HOME` | Where state, logs and the socket live (default `~/.cache`) |
| `XDG_CONFIG_HOME` | Where the saved language lives (default `~/.config`) |

## Languages

The whole interface is translated. Today: **English** (base) and **Spanish**. A missing
translation falls back to English.

**The first time you start moonshell in a terminal, it asks which language you want**
(suggesting your system's) and saves the answer in `~/.config/moonshell/config.json`:

```
$ moonshell
Welcome to moonshell! Which language do you want to use?
  1) English (en)  ←
  2) Español (es)
Choose [1-2, Enter = English]: 2
✓ Guardado: Español (~/.config/moonshell/config.json). Cámbialo cuando quieras con: moonshell lang
```

- It **never asks without a terminal**, and `--no-lang-prompt` skips the question.
- `moonshell lang` shows the language and where it comes from; `moonshell lang es`
  changes it; `moonshell lang --reset` forgets it.
- Priority: `MOONSHELL_LANG` → the saved language → your system's (`LC_ALL`,
  `LC_MESSAGES`, `LANG`) → English.
- Messages that come from the daemon itself (errors, remote install steps) and the
  internal design docs are English/Spanish only as written.

### Adding a language

moonshell uses **JSON message catalogs** (like i18next or Chrome extensions): one file per
language in [`i18n/`](i18n), all with the same keys, embedded into the binary.

1. Copy `i18n/en.json` to `i18n/<code>.json` (ISO 639-1: `fr`, `de`…).
2. Translate **the values**, never the keys. Keep the variables in braces (`{n}`,
   `{name}`…) as they are.
3. Plurals: `{"one": "…", "other": "…"}`.
4. `_meta.name` is the language's own name (shown in the language picker).
5. Run `go test ./i18n`: it checks that every key and variable is there, nothing is left
   over, and every key used in the code exists.
6. Optional: `README.<code>.md`, demo names in `docs/screenshots.py` and
   `python3 docs/screenshots.py <code>`.

## Development

```bash
make check          # gofmt, go vet and the tests with -race (what CI runs)
make build          # ./moonshell, static (CGO_ENABLED=0)
make screenshots    # regenerate docs/img/<lang>/*.png (needs tmux + Chromium)
```

Code layout: `cmd/moonshell` (entry point), `daemon` (Unix socket server, sudo, remote
hub), `scheduler` (worker pool + DAG), `exec` (runs tasks in a pty in the user's shell),
`progress` (progress strategies), `store` (data model and `state.json`), `tasklog`,
`tui` (Bubble Tea UI), `tuikit` (reusable TUI pieces) and `i18n`. The design notes and
technical spec (Spanish) are in [`docs/`](docs).

See [CONTRIBUTING.md](CONTRIBUTING.md) to contribute and [SECURITY.md](SECURITY.md) to
report a vulnerability.

## License

[MIT](LICENSE)
