#!/usr/bin/env python3
"""Regenerates the README screenshots (docs/img/<lang>/*.png).

    make build && python3 docs/screenshots.py      # every language in i18n/
    python3 docs/screenshots.py es                 # just one

Runs the real ./moonshell binary inside a detached tmux session with its own
temporary HOME, cache and config directories (so your tasks, templates and
saved language are never touched), drives it with key presses, captures the
pane with its colors (tmux capture-pane -e), turns the ANSI into HTML and
photographs it with headless Chromium.

A fake `sudo` that always says "not in sudoers" is put first on the daemon's
PATH: otherwise the daemon would ask for your sudo password on start-up and
the demo key presses would end up typed into that prompt.

Needs: tmux, chromium (or google-chrome), pv and ping.
"""
import html
import os
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BIN = ROOT / "moonshell"
COLS, ROWS, MENU_ROWS = 132, 22, 34
SOCK = "moonshell-shots"

# Per language: names of the demo files and directories.
DEMO = {
    "en": {"project": "projects/website", "img": "dataset.img", "tar": "photos-2025.tar", "backup": "backup"},
    "es": {"project": "proyectos/web", "img": "datos.img", "tar": "fotos-2025.tar", "backup": "copia"},
}


def tasks(d):
    """The tasks typed into the TUI, in order. 'after:N' makes a dependency."""
    return [
        "ping -i 0.3 -c 200 127.0.0.1",
        f"pv -qL 12m {d['img']} > {d['backup']}/{d['img']}",
        f"zstd -q {d['backup']}/{d['img']} after:2",
        f"pv -qL 7m {d['tar']} > {d['backup']}/{d['tar']}",
        f"sha256sum {d['tar']}",
    ]


def draft(d):
    return f"xz -T0 {d['backup']}/{d['tar']} after:4"


# ── tmux ─────────────────────────────────────────────────────────────────────

def tmux(*args, check=True):
    return subprocess.run(["tmux", "-L", SOCK, *args], check=check, capture_output=True, text=True)


def keys(*ks, pause=0.35):
    for k in ks:
        tmux("send-keys", k)
        time.sleep(pause)


def type_task(text):
    keys("a")
    tmux("send-keys", "-l", text)
    time.sleep(0.2)
    keys("Enter", pause=0.6)


def capture():
    return tmux("capture-pane", "-e", "-p").stdout.removesuffix("\n")


# ── ANSI → HTML ──────────────────────────────────────────────────────────────

BASIC = ["#15161e", "#f7768e", "#9ece6a", "#e0af68", "#7aa2f7", "#bb9af7", "#7dcfff", "#a9b1d6"]
BRIGHT = ["#414868", "#ff899d", "#9fe044", "#faba4a", "#8db0ff", "#c7a9ff", "#a4daff", "#c0caf5"]


def xterm256(n):
    if n < 8:
        return BASIC[n]
    if n < 16:
        return BRIGHT[n - 8]
    if n < 232:
        n -= 16
        lv = [0, 95, 135, 175, 215, 255]
        return "#%02x%02x%02x" % (lv[n // 36], lv[(n // 6) % 6], lv[n % 6])
    g = 8 + (n - 232) * 10
    return "#%02x%02x%02x" % (g, g, g)


def ansi_to_html(text):
    out, st = [], {}

    def style():
        css = []
        if "fg" in st:
            css.append("color:" + st["fg"])
        if "bg" in st:
            css.append("background:" + st["bg"])
        if st.get("bold"):
            css.append("font-weight:700")
        if st.get("faint"):
            css.append("opacity:.6")
        if st.get("italic"):
            css.append("font-style:italic")
        if st.get("reverse"):
            css.append("filter:invert(1)")
        return ";".join(css)

    open_span = False
    for part in re.split(r"(\x1b\[[0-9;:]*m)", text):
        m = re.fullmatch(r"\x1b\[([0-9;:]*)m", part)
        if not m:
            if part:
                out.append(html.escape(part))
            continue
        codes = [int(c) if c else 0 for c in m.group(1).replace(":", ";").split(";")]
        i = 0
        while i < len(codes):
            c = codes[i]
            if c == 0:
                st = {}
            elif c == 1:
                st["bold"] = True
            elif c == 2:
                st["faint"] = True
            elif c == 3:
                st["italic"] = True
            elif c == 7:
                st["reverse"] = True
            elif c == 22:
                st.pop("bold", None), st.pop("faint", None)
            elif c == 23:
                st.pop("italic", None)
            elif c == 27:
                st.pop("reverse", None)
            elif 30 <= c <= 37:
                st["fg"] = BASIC[c - 30]
            elif 90 <= c <= 97:
                st["fg"] = BRIGHT[c - 90]
            elif 40 <= c <= 47:
                st["bg"] = BASIC[c - 40]
            elif 100 <= c <= 107:
                st["bg"] = BRIGHT[c - 100]
            elif c == 39:
                st.pop("fg", None)
            elif c == 49:
                st.pop("bg", None)
            elif c in (38, 48) and i + 1 < len(codes):
                key = "fg" if c == 38 else "bg"
                if codes[i + 1] == 2 and i + 4 < len(codes):
                    st[key] = "#%02x%02x%02x" % tuple(codes[i + 2:i + 5])
                    i += 4
                elif codes[i + 1] == 5 and i + 2 < len(codes):
                    st[key] = xterm256(codes[i + 2])
                    i += 2
            i += 1
        if open_span:
            out.append("</span>")
        s = style()
        open_span = bool(s)
        if s:
            out.append(f'<span style="{s}">')
    if open_span:
        out.append("</span>")
    return "".join(out)


def page(body):
    return f"""<!doctype html><meta charset="utf-8"><style>
body{{margin:0;background:#0d1117}}
.win{{margin:18px;border:1px solid #30363d;border-radius:10px;overflow:hidden;background:#1a1b26;display:inline-block}}
.bar{{height:30px;background:#21262d;display:flex;align-items:center;gap:8px;padding:0 12px}}
.bar i{{width:12px;height:12px;border-radius:50%;display:inline-block}}
pre{{width:{COLS}ch;margin:0;padding:12px 14px 14px;font:14px/1.3 'DejaVu Sans Mono','Menlo','Consolas',monospace;color:#c0caf5}}
</style>
<div class="win"><div class="bar"><i style="background:#ff5f56"></i><i style="background:#ffbd2e"></i><i style="background:#27c93f"></i></div>
<pre>{body}</pre></div>"""


def shoot(chromium, html_file, png, rows):
    width = int(COLS * 8.43) + 70
    height = int(rows * 18.2) + 100
    subprocess.run([chromium, "--headless=new", "--no-sandbox", "--disable-gpu", "--hide-scrollbars",
                    "--force-device-scale-factor=2", f"--window-size={width},{height}",
                    f"--screenshot={png}", html_file.as_uri()],
                   check=True, capture_output=True, timeout=60)


def kill_demo_processes(tmp):
    """Stop anything still running from the demo (normally Q already did).
    Matches on the demo's private XDG_CACHE_HOME, so a real moonshell daemon
    started from the same binary is never touched."""
    marker = f"XDG_CACHE_HOME={tmp / 'cache'}".encode()
    for proc in Path("/proc").iterdir():
        if not proc.name.isdigit():
            continue
        try:
            if marker in (proc / "environ").read_bytes().split(b"\0"):
                os.kill(int(proc.name), 15)
        except (OSError, ValueError):
            pass


# ── one language ─────────────────────────────────────────────────────────────

def run_lang(chromium, lang):
    d = DEMO.get(lang, DEMO["en"])
    out_dir = ROOT / "docs" / "img" / lang
    out_dir.mkdir(parents=True, exist_ok=True)
    # Short base path: the daemon's Unix socket path must stay under 108 bytes.
    tmp = Path(tempfile.mkdtemp(prefix="ms-", dir="/tmp"))
    try:
        home, shim = tmp / "home", tmp / "shim"
        work = home / d["project"]
        (work / d["backup"]).mkdir(parents=True)
        shim.mkdir()
        for rc in (".zshrc", ".bashrc", ".profile", ".zprofile"):
            (home / rc).write_text("")
        fake_sudo = shim / "sudo"
        fake_sudo.write_text("#!/bin/sh\necho 'demo is not in the sudoers file.' >&2\nexit 1\n")
        fake_sudo.chmod(0o755)
        with open(work / d["img"], "wb") as f:
            f.truncate(400 * 1024 * 1024)
        with open(work / d["tar"], "wb") as f:
            f.truncate(260 * 1024 * 1024)

        env = {
            "HOME": str(home),
            "XDG_CACHE_HOME": str(tmp / "cache"),
            "XDG_CONFIG_HOME": str(tmp / "config"),
            "MOONSHELL_LANG": lang,
            "TERM": "xterm-256color",
            "COLORTERM": "truecolor",
            "PATH": f"{shim}:{os.environ.get('PATH', '/usr/bin:/bin')}",
        }
        tmux("kill-server", check=False)
        args = ["new-session", "-d", "-x", str(COLS), "-y", str(ROWS), "-c", str(work)]
        for k, v in env.items():
            args += ["-e", f"{k}={v}"]
        # tmux starts the command through the user's shell, whose startup files
        # (e.g. NixOS's /etc/zshenv) may rewrite PATH: set it again with env.
        tmux(*args, f"exec env PATH={shlex.quote(env['PATH'])} {shlex.quote(str(BIN))}")
        time.sleep(1.5)

        for t in tasks(d):
            type_task(t)
        keys("P", "BSpace")                             # pool size 2 → 3
        tmux("send-keys", "-l", "3")
        keys("Enter")
        keys("R", pause=1.0)
        if "⚠" in capture():          # pre-flight warnings: run anyway
            keys("Enter", pause=0.8)
        type_task(draft(d))
        time.sleep(4)

        shots = {}
        keys(*["k"] * 6, "j", "j", "j")                  # cursor on the fourth task
        shots["main.png"] = capture()
        tmux("resize-window", "-y", str(MENU_ROWS))   # the full menu is taller
        time.sleep(0.5)
        keys("?", pause=0.6)
        shots["menu.png"] = capture()
        tmux("resize-window", "-y", str(ROWS))
        time.sleep(0.5)
        keys("Escape", *["k"] * 3, "l", pause=0.6)      # the ping task (first), with its log
        time.sleep(1.5)
        shots["log.png"] = capture()
        keys("l", "g", pause=0.6)
        shots["dag.png"] = capture()
        keys("Escape", "Q", pause=0.5)

        for name, raw in shots.items():
            html_file = tmp / "shot.html"
            html_file.write_text(page(ansi_to_html(raw)), encoding="utf-8")
            shoot(chromium, html_file, out_dir / name, raw.count("\n") + 1)
            print("  ✓", (out_dir / name).relative_to(ROOT))
    finally:
        tmux("kill-server", check=False)
        kill_demo_processes(tmp)
        shutil.rmtree(tmp, ignore_errors=True)


def main():
    if not BIN.exists():
        sys.exit("build first: make build")
    for tool in ("tmux", "pv", "ping"):
        if not shutil.which(tool):
            sys.exit(f"{tool} is required")
    chromium = shutil.which("chromium") or shutil.which("google-chrome") or shutil.which("chromium-browser")
    if not chromium:
        sys.exit("chromium or google-chrome is required")
    langs = sys.argv[1:] or sorted(p.stem for p in (ROOT / "i18n").glob("*.json"))
    for lang in langs:
        print(lang)
        run_lang(chromium, lang)


if __name__ == "__main__":
    main()
