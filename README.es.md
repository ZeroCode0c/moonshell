# moonshell

[English](README.md) · **Español**

[![ci](https://github.com/ZeroCode0c/moonshell/actions/workflows/ci.yml/badge.svg)](https://github.com/ZeroCode0c/moonshell/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/ZeroCode0c/moonshell.svg)](https://pkg.go.dev/github.com/ZeroCode0c/moonshell)
![Linux](https://img.shields.io/badge/platform-linux-blue)
[![MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)

**Una interfaz de terminal para encolar, encadenar y vigilar comandos de shell largos — con
barras de progreso reales, velocidad y ETA para programas que nunca muestran nada.** Las
tareas corren en un daemon en segundo plano: puedes cerrar la TUI, volver más tarde y todo
sigue en marcha.

![moonshell: tres tareas ejecutándose con progreso, velocidad y ETA; una bloqueada por una dependencia, una en cola y un borrador](docs/img/es/main.png)

- **Progreso para cualquier comando.** moonshell lee `/proc/<pid>/io` (y la herramienta
  `progress` para coreutils si está instalada) para mostrar porcentaje, bytes, velocidad y
  ETA de `cp`, `dd`, `rsync`, `gzip`, `pv`, tuberías… sin modificarlos.
- **Dependencias (DAG).** `gzip grande.tar after:2` espera a la tarea #2. Escribe un
  pipeline entero como borradores y lánzalo con una tecla.
- **Control real.** Pausa/reanudación (SIGSTOP/SIGCONT a todo el grupo de procesos),
  cancelar, volver a borrador, reordenar la cola y cambiar el tamaño del pool en caliente.
- **Sobrevive a la TUI.** Un daemon es el dueño de las tareas; sal con `q` y siguen
  ejecutándose.
- **Logs en vivo.** Log por tarea en vista dividida, a través de un pty real: los programas
  conservan sus colores y sus barras de progreso.
- **Comprobaciones previas.** Antes de ejecutar avisa de errores de sintaxis, comandos
  desconocidos, rutas o variables que faltan y dos tareas escribiendo el mismo archivo.
- **Tu shell, tus alias.** Las tareas corren en tu shell de login (`-i -l`), así que alias,
  funciones y cambios de PATH funcionan tal cual. `sudo` dentro de una tarea funciona tras
  autenticarte una vez desde la TUI.
- **Plantillas** para los comandos que repites, e interfaz en **inglés/español**.

## Cómo se ve

<table>
<tr>
<td width="50%"><img src="docs/img/es/log.png" alt="Vista dividida con el log en vivo de una tarea en ejecución"/></td>
<td width="50%"><img src="docs/img/es/dag.png" alt="Vista DAG: tareas agrupadas por cadenas de dependencias"/></td>
</tr>
<tr>
<td><b>Log en vivo.</b> <code>l</code> abre la salida de la tarea seleccionada junto a la cola.</td>
<td><b>Vista DAG.</b> <code>g</code> muestra cómo dependen unas tareas de otras.</td>
</tr>
<tr>
<td colspan="2"><img src="docs/img/es/menu.png" alt="El menú ? con todas las acciones disponibles para la tarea seleccionada"/></td>
</tr>
<tr>
<td colspan="2"><b>Un menú para todo.</b> <code>?</code> lista cada acción que aplica en ese momento, con su tecla.</td>
</tr>
</table>

<sub>Capturas del binario real con datos de demostración; se regeneran con
<code>make screenshots</code> (necesita tmux y Chromium).</sub>

## Instalación

moonshell funciona en **Linux** (el seguimiento del progreso depende de `/proc`).

**Binario precompilado** (amd64, arm64, armv7) desde la
[página de releases](https://github.com/ZeroCode0c/moonshell/releases):

```bash
tar xzf moonshell_*_linux_amd64.tar.gz
install -Dm755 moonshell ~/.local/bin/moonshell
```

**Con Go** (1.22+):

```bash
go install github.com/ZeroCode0c/moonshell/cmd/moonshell@latest
```

**Con Nix** (flake):

```bash
nix run github:ZeroCode0c/moonshell
# o: inputs.moonshell.url = "github:ZeroCode0c/moonshell";
#    e instala moonshell.packages.${system}.default
```

**Desde el código fuente:**

```bash
git clone https://github.com/ZeroCode0c/moonshell && cd moonshell
make install            # binario estático en ~/.local/bin (PREFIX=… para cambiarlo)
```

Opcional: [`progress`](https://github.com/Xfennec/progress) para un progreso más preciso
con coreutils, y `wl-copy` (Wayland) para copiar logs al portapapeles.

## Uso

```bash
moonshell                # abre la TUI (arranca el daemon si no está corriendo)
```

Pulsa `a`, escribe un comando y Enter: se añade como **borrador**. Pulsa `r` para
ejecutarlo, o añade varios y pulsa `R` para ejecutar todos los borradores. Añade
`after:N` (o `after:1,3`) para que una tarea espere a otras.

| Tecla | Acción |
|---|---|
| `↑`/`k` `↓`/`j` | Mover el cursor |
| `K` / `J` | Subir / bajar la tarea en la cola |
| `a` | Añadir una tarea (borrador) |
| `r` / `R` | Ejecutar el borrador seleccionado / todos los borradores |
| `p` | Pausar / reanudar |
| `x` | Cancelar (la tarea se queda; `b` la devuelve a borrador) |
| `m` | Editar: comando, directorio de trabajo, dependencias, equipo |
| `A` | Editor de dependencias (impide ciclos) |
| `y` / `d` | Duplicar / eliminar |
| `l` | Mostrar/ocultar el panel de log (`<` `>` para desplazarlo) |
| `c` | Copiar el log al portapapeles |
| `e` | Ver el error completo de una tarea fallida |
| `g` | Vista DAG |
| `T` / `t` / `M` | Guardar como plantilla / usar una plantilla / gestionar plantillas |
| `P` | Tamaño del pool de workers |
| `S` | Autenticar sudo (solo aparece cuando hace falta) |
| `D` | Log de eventos del daemon / sistema |
| `?` | Menú con todas las acciones disponibles ahora |
| `q` / `Q` | Salir de la TUI (el daemon sigue) / salir y detener el daemon |

Otros comandos:

```bash
moonshell daemon [--debug]   # ejecuta el daemon en primer plano
moonshell lang [CÓDIGO]      # muestra o cambia el idioma (--reset para olvidarlo)
moonshell version
moonshell help
```

### Archivos

| Ruta | Contenido |
|---|---|
| `~/.cache/moonshell/state.json` | Tareas, plantillas, equipos y tamaño del pool |
| `~/.cache/moonshell/logs/` | Salida de cada tarea |
| `~/.cache/moonshell/daemon.sock` | Socket Unix del daemon (modo 0600) |
| `~/.cache/moonshell/daemon.log` | Log de depuración (solo con `--debug`) |
| `~/.config/moonshell/config.json` | Idioma guardado |

`~/.cache` y `~/.config` respetan `XDG_CACHE_HOME` y `XDG_CONFIG_HOME`.

### Equipos remotos (experimental)

El daemon también puede actuar como hub y reenviar tareas a daemons de moonshell en otras
máquinas (`H` en la TUI, instalados por SSH). **Todavía no funciona de extremo a extremo**,
el enlace TCP no va cifrado (solo un token compartido) y está desactivado mientras no
añadas un equipo. El estado actual está en [docs/design.es.md](docs/design.es.md).

## Variables de entorno

| Variable | Uso |
|---|---|
| `MOONSHELL_LANG` | Idioma de la interfaz para esta ejecución (`en`, `es`…); manda sobre el guardado |
| `MOONSHELL_TOKEN` | Token para `moonshell daemon --tcp-port` (en vez de `--token`, para que no aparezca en `ps`) |
| `XDG_CACHE_HOME` | Dónde viven el estado, los logs y el socket (por defecto `~/.cache`) |
| `XDG_CONFIG_HOME` | Dónde se guarda el idioma (por defecto `~/.config`) |

## Idiomas

Toda la interfaz está traducida. Hoy: **inglés** (base) y **español**. Una traducción que
falte cae al inglés.

**La primera vez que abres moonshell en una terminal te pregunta qué idioma quieres**
(sugiriendo el del sistema) y guarda la respuesta en `~/.config/moonshell/config.json`:

```
$ moonshell
¡Bienvenido a moonshell! ¿Qué idioma quieres usar?
  1) English (en)
  2) Español (es)  ←
Elige [1-2, Enter = Español]: 
✓ Guardado: Español (~/.config/moonshell/config.json). Cámbialo cuando quieras con: moonshell lang
```

- **Nunca pregunta sin terminal**, y `--no-lang-prompt` se salta la pregunta.
- `moonshell lang` muestra el idioma y de dónde sale; `moonshell lang en` lo cambia;
  `moonshell lang --reset` lo olvida.
- Prioridad: `MOONSHELL_LANG` → el idioma guardado → el del sistema (`LC_ALL`,
  `LC_MESSAGES`, `LANG`) → inglés.
- Los mensajes que genera el propio daemon (errores, pasos de la instalación remota) y los
  documentos internos de diseño están solo en el idioma en que se escribieron.

### Añadir un idioma

moonshell usa **catálogos de mensajes JSON** (como i18next o las extensiones de Chrome): un
archivo por idioma en [`i18n/`](i18n), todos con las mismas claves, embebidos en el binario.

1. Copia `i18n/en.json` a `i18n/<código>.json` (ISO 639-1: `fr`, `de`…).
2. Traduce **los valores**, nunca las claves. Deja las variables entre llaves (`{n}`,
   `{name}`…) tal cual.
3. Plurales: `{"one": "…", "other": "…"}`.
4. `_meta.name` es el nombre del idioma en ese idioma (sale en el selector).
5. Ejecuta `go test ./i18n`: comprueba que están todas las claves y variables, que no sobra
   ninguna y que toda clave usada en el código existe.
6. Opcional: `README.<código>.md`, nombres de demo en `docs/screenshots.py` y
   `python3 docs/screenshots.py <código>`.

## Desarrollo

```bash
make check          # gofmt, go vet y los tests con -race (lo mismo que el CI)
make build          # ./moonshell, estático (CGO_ENABLED=0)
make screenshots    # regenera docs/img/<idioma>/*.png (necesita tmux + Chromium)
```

Estructura: `cmd/moonshell` (punto de entrada), `daemon` (servidor del socket Unix, sudo,
hub remoto), `scheduler` (pool de workers + DAG), `exec` (ejecuta tareas en un pty con la
shell del usuario), `progress` (estrategias de progreso), `store` (modelo de datos y
`state.json`), `tasklog`, `tui` (interfaz Bubble Tea), `tuikit` (piezas de TUI
reutilizables) e `i18n`. Las notas de diseño y la especificación técnica están en
[`docs/`](docs).

Lee [CONTRIBUTING.md](CONTRIBUTING.md) para contribuir y [SECURITY.md](SECURITY.md) para
reportar una vulnerabilidad.

## Licencia

[MIT](LICENSE)
