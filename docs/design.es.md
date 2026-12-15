# moonshell — Documento de proyecto

> Notas internas de diseño y estado (solo en español por ahora). La documentación de uso está en el [README](../README.es.md).

## Visión

TUI en Go para ejecutar y encadenar comandos de shell con **visibilidad real de progreso**, velocidad y ETA. Las tareas forman un DAG de dependencias y se ejecutan en segundo plano mediante un daemon, de modo que la TUI puede cerrarse y reabrirse sin interrumpir nada. El objetivo a largo plazo es poder gestionar tareas tanto en local como en máquinas remotas desde una sola TUI.

> **Nombre**: renombrado de `shellscheduler` → `moonshell` durante el desarrollo. Todos los paths, imports y binarios ya usan el nombre nuevo.

---

## Estado Actual

### Sistema local — FUNCIONA

| Feature | Estado |
|---------|--------|
| Cola de tareas con pool de workers ajustable en runtime | ✅ |
| DAG de dependencias (BLOCKED → QUEUED automático) | ✅ |
| Estados: DRAFT → BLOCKED/QUEUED → RUNNING → DONE/FAILED/CANCELLED | ✅ |
| Pausa / Resume (SIGSTOP/SIGCONT al process group) | ✅ |
| Cancelar tarea (mantiene en lista, resetteable) | ✅ |
| Reset a DRAFT desde cualquier estado terminal | ✅ |
| Reordenar cola (K / J) | ✅ |
| Duplicar tarea | ✅ |
| Daemon con Unix socket + persistencia JSON | ✅ |
| Progreso vía `/proc/<pid>/io` (`rchar`/`wchar`) | ✅ |
| Integración con herramienta `progress` para coreutils | ✅ |
| Auto-detección del archivo de entrada para calcular el total | ✅ |
| Velocidad y ETA en tiempo real | ✅ |
| Panel de log en split-view (stdout+stderr fusionados vía pty, colores reales del programa) | ✅ |
| Copiar log al portapapeles (`wl-copy`) | ✅ |
| WorkDir por tarea con valor por defecto al CWD | ✅ |
| Editor de dependencias con detección de ciclos | ✅ |
| Modal de edición unificado (comando / workdir / deps / host) | ✅ |
| Confirmación de eliminación (alerta si hay dependientes) | ✅ |
| Validación pre-commit (sintaxis, ejecutable, paths, env, conflictos) | ✅ |
| Vista overlay DAG | ✅ |
| Menú contextual unificado (`?`) | ✅ |
| Captura de stderr completo en tarea fallida | ✅ |
| Historial de log en disco por tarea | ✅ |
| Templates: guardar, cargar, renombrar, editar comando, eliminar | ✅ |
| Soporte sudo: detección automática, autenticación por TUI, keep-alive | ✅ |
| Editor de deps: muestra dependencias huérfanas (tareas eliminadas) | ✅ |
| Panel de log: scroll con `<`/`>`, indicador de posición, clamping | ✅ |
| Interfaz multilingüe (catálogos `i18n/*.json`, inglés + español), idioma guardado y pregunta en el primer arranque | ✅ |

### Sistema remoto — IMPLEMENTADO, NO FUNCIONA AÚN

| Feature | Estado |
|---------|--------|
| Modelo Host (alias, SSHAddr, puerto, token, install path) | ✅ código |
| Persistencia de hosts en `state.json` (sin archivo externo) | ✅ código |
| Gestión de hosts desde TUI (`H` → Host Manager) | ✅ código |
| Auto-install via SSH: detect arch + cross-compile + scp + start | ✅ código |
| Autenticación TCP con token (primer mensaje Auth) | ✅ código |
| Hub-and-spoke: daemon local conecta a remotos vía TCP | ✅ código |
| Routing de comandos a daemon remoto por taskID | ✅ código |
| Merge de tareas remotas en la TUI (columna HOST) | ✅ código |
| Selección de host al crear/editar tarea DRAFT | ✅ código |
| `--tcp-port` / `--token` / `--debug` en el binario daemon | ✅ código |
| **Conexión real que funciona de extremo a extremo** | ❌ pendiente |

---

## Por qué falla el sistema remoto

El install termina sin error pero el daemon remoto no llega a escuchar en el puerto TCP. Historial del debugging:

1. **Binario incompatible (resuelto)**: el binario local estaba enlazado dinámicamente contra el store de Nix (`/nix/store/…/ld-linux-x86-64.so.2`). Ubuntu 24.04 no tiene esa ruta → "required file not found". **Fix**: build siempre con `CGO_ENABLED=0` (`make build`). El install ahora cross-compila para la arch remota detectada con `uname -sm`.

2. **Scanner buffer perdido en dialRemote (resuelto)**: `dialRemote` creaba un `bufio.Scanner`, leía el `AuthOK`, y devolvía solo el `net.Conn`. `connectRemote` creaba un segundo scanner sobre la misma conn. Si el daemon remoto enviaba `AuthOK` + `StateSnapshot` en el mismo read TCP, el `StateSnapshot` quedaba en el buffer interno del primer scanner y se perdía para siempre. **Fix**: `dialRemote` ahora devuelve `(net.Conn, *bufio.Scanner, error)` y `connectRemote` reutiliza ese scanner.

3. **CommitAll ignoraba tareas remotas (resuelto)**: `CmdCommitAll` llamaba a `sched.CommitAll()` que hacía commit de todos los DRAFTs incluyendo los que tenían `HostID`, ejecutándolos en local. **Fix**: `commitAllRemoteDrafts()` primero mueve cada DRAFT con HostID a su remoto antes de llamar al scheduler local.

4. **Problema pendiente**: aunque el binario ahora es estático y debería ejecutarse en Ubuntu 24.04, la conexión sigue fallando. El daemon en remoto no levanta el puerto 8787 en los 15 segundos de timeout. Posibles causas aún sin confirmar:
   - Firewall (UFW en Ubuntu 24.04 bloquea el puerto 8787)
   - El daemon arranca pero falla al crear `~/.cache/moonshell/` o el socket Unix
   - El `nohup … &` por SSH no desvincula el proceso correctamente antes de que cierre la sesión SSH
   - La arquitectura de la máquina remota no es la que detecta `uname -m` (poco probable)

**Para debuggear cuando se retome:**
```bash
# En la máquina remota:
cat /tmp/moonshell.log               # ver por qué falló el daemon
ufw status                           # comprobar firewall
ss -tlnp | grep 8787                 # ver si algo escucha en el puerto
~/.local/bin/moonshell daemon --tcp-port 8787 --token test  # arrancar manual
```

```bash
# En local, con debug activo:
# Lanzar moonshell y ver ~/.cache/moonshell/daemon.log
# El flag --debug se activa con: moonshell daemon --debug
```

---

## Arquitectura

```
moonshell/
  cmd/moonshell/
    main.go           — entry point: TUI o daemon (args: "daemon [--tcp-port N] [--token T] [--debug]")
  daemon/
    daemon.go         — loop principal Unix socket; hub hacia remotos; routing taskHost map
    proto.go          — tipos Cmd/Evt y todas las constantes del protocolo
    sudo.go           — checkSudo, authSudo, keepSudoAlive
    sudoctl.go        — retiene password mientras SudoOK, writeAskpassScript (ver "askpass helper")
  scheduler/
    scheduler.go      — pool + DAG + Templates; goroutines por tarea
    dag.go            — resolución de dependencias, propagación DONE→QUEUED, ciclos
  exec/
    exec.go           — runner shell, process group, fan-out I/O, observer 500ms
  progress/
    strategy.go       — interface Strategy
    procio.go         — ProcIORead, ProcIOWrite, FileGrowth, FileSize
    cmd.go            — ProgressCmd (herramienta `progress`), childPIDs
    regex.go          — StdoutRegex
    composite.go      — Composite
    auto.go           — ForCommand: elige estrategia por nombre del binario
  i18n/
    i18n.go           — T(key, vars…), plurales one/other, Match/Resolve del idioma
    config.go         — idioma guardado (~/.config/moonshell/config.json) + pregunta inicial
    en.json, es.json  — catálogos (en = base y fallback)
  store/
    model.go          — Task, Template, Host, Status, ProgressCfg, State
    store.go          — load/save state.json, DataDir/LogDir/SocketPath
  remote/
    ssh.go            — RunCmd, CopyFile, WaitPort, CanSSH vía binarios ssh/scp del sistema
    install.go        — Install: detecta arch, cross-compila, scp, start daemon
  tasklog/
    writer.go         — LogWriter: archivo en disco + callbacks por línea
    ring.go           — RingBuffer (últimas N líneas para la TUI)
  tuikit/
    commands/
      commands.go     — Cmd[M], Set[M]: registro genérico de acciones para TUI
    layout/
      layout.go       — Truncate, PadRight, HRule, Box, Width
    modal/
      modal.go        — Item, renderizado genérico de modales choice
    theme/
      eldritch.go     — constantes de color del tema Eldritch dark
    widget/
      progress.go     — barra de progreso reutilizable
      scroll.go       — Scroll: estado de scroll anclado al fondo (Offset, Window, Clamp…)
  tui/
    model.go          — Bubbletea model; todos los modos de interacción
    view.go           — render: tabla, barras, modales, split-view log, hosts (tema Eldritch)
    keys.go           — keybindings
    commands.go       — UICmd, normalCmds() — fuente única de verdad para todas las acciones
    validate.go       — validaciones pre-commit
    dagview.go        — overlay del grafo DAG
    client.go         — cliente del Unix socket
```

### Flujo de arranque

```
moonshell                          moonshell daemon
    │                                    │
    ├─ Dial Unix socket ──────────────► Accept
    │     (si falla, lanza daemon)        │
    │                                     ├─ scheduler.New(pool, logDir)
    │                                     ├─ daemon.New(sched, store, sock, token, hosts)
    │                                     ├─ go connectRemote(h) × len(hosts)
    │  Subscribe                          │
    │ ──────────────────────────────────► │
    │  StateSnapshot (tasks+templates+    │
    │    hosts+hostStatus)                │
    │ ◄────────────────────────────────── │
    │                                     │
    │  [usuario interactúa]               │
    │  Cmd {type, id, ...}                │
    │ ──────────────────────────────────► dispatch()
    │                                        ├─ si taskHost[id] != "" → forwardToRemote()
    │                                        └─ si no → sched.XxxTask()
    │  Evt (StateSnapshot / LogLine)      │
    │ ◄────────────────────────────────── │
```

### Arquitectura remota (hub-and-spoke)

```
TUI ──Unix──► daemon local ──TCP──► daemon remoto A
                                 └──TCP──► daemon remoto B
```

- La TUI **solo habla con el daemon local** via Unix socket.
- El daemon local actúa como **hub**: conecta a daemons remotos vía TCP y hace proxy de comandos/eventos.
- Los daemons remotos son **el mismo binario** arrancado con `--tcp-port` y `--token`.
- Las tareas DRAFT con `HostID` viven en el scheduler local hasta que se hace commit, momento en el que se mueven al daemon remoto.
- El mapa `taskHost map[string]string` en el daemon local enruta cada comando al destino correcto.

### Autenticación TCP

Cuando el daemon arranca con `--token`:
1. El primer mensaje del cliente debe ser `{"type":"Auth","token":"<token>"}`.
2. El daemon responde `{"type":"AuthOK"}` si es correcto, o `{"type":"Error"}` y cierra.
3. A partir de ahí el protocolo es idéntico al del Unix socket.

---

## Build y ejecución

```bash
# Compilar (siempre CGO_ENABLED=0 para binario estático portable)
make build          # produce ./moonshell

# Ejecutar TUI (arranca el daemon automáticamente si no está corriendo)
./moonshell

# Arrancar daemon manualmente (modo local)
./moonshell daemon

# Arrancar daemon como target remoto (en la máquina remota)
./moonshell daemon --tcp-port 8787 --token <secreto>

# Arrancar daemon con log de debug
./moonshell daemon --debug
# El log se escribe en ~/.cache/moonshell/daemon.log

# Limpiar
make clean
```

### Paths en disco

| Path | Contenido |
|------|-----------|
| `~/.cache/moonshell/state.json` | Tareas, templates, hosts, pool size |
| `~/.cache/moonshell/logs/<id>-<ts>.log` | Log de salida de cada tarea |
| `~/.cache/moonshell/daemon.sock` | Unix socket del daemon |
| `~/.cache/moonshell/daemon.log` | Log de debug del daemon (solo con `--debug`) |
| `~/.local/bin/moonshell` | Ruta de instalación por defecto en remotos |
| `/tmp/moonshell.log` | Log de arranque del daemon remoto (en la máquina remota) |

---

## Teclado

| Tecla | Acción |
|-------|--------|
| `↑` / `k` | Cursor arriba |
| `↓` / `j` | Cursor abajo |
| `K` / `J` | Reordenar tarea arriba/abajo en la cola |
| `a` | Añadir tarea nueva (DRAFT) |
| `r` | Commit tarea seleccionada (DRAFT → QUEUED/BLOCKED) |
| `R` | Commit todas las DRAFTs |
| `b` | Reset a DRAFT (desde estado terminal, QUEUED o BLOCKED) |
| `x` | Cancelar tarea activa |
| `p` | Pausa / Resume |
| `m` | Modal de edición → `e` comando, `w` workdir, `A` deps, `h` host (solo DRAFT) |
| `w` | Editar workdir directamente |
| `A` | Abrir editor de dependencias |
| `y` | Duplicar tarea (copia en DRAFT) |
| `d` | Eliminar tarea (confirmación; alerta si tiene dependientes) |
| `T` | Guardar tarea como template |
| `t` | Cargar template (siempre visible, incluso sin templates guardados) |
| `M` | Administrar templates directo — renombrar/editar/eliminar |
| `P` | Cambiar tamaño del pool |
| `H` | Gestionar hosts remotos |
| `S` | Autenticar sudo (aparece solo cuando es necesario) |
| `D` | Ver log de debug del daemon |
| `l` | Toggle panel de log (split-view) |
| `<` / `>` | Scroll arriba / abajo en el panel de log |
| `c` | Copiar log al portapapeles (`wl-copy`) |
| `e` | Ver mensaje de error completo |
| `g` | Vista overlay del DAG |
| `?` | Menú contextual unificado |
| `q` | Salir TUI (daemon sigue corriendo) |
| `Q` | Salir TUI y detener daemon (cancela todo) |

---

## Protocolo TUI ↔ Daemon (JSON por línea)

### Comandos (TUI → Daemon)

| Tipo | Campos relevantes |
|------|------------------|
| `Auth` | `token` |
| `Subscribe` | — |
| `GetState` | — |
| `AddTask` | `task`, `host_id` (opcional: envía directo al remoto) |
| `CommitTask` | `id` |
| `CommitAll` | — |
| `PauseTask` | `id` |
| `ResumeTask` | `id` |
| `CancelTask` | `id` |
| `ResetTask` | `id` |
| `RemoveTask` | `id` |
| `MoveUp` / `MoveDown` | `id` |
| `SetPool` | `size` |
| `SetDeps` | `id`, `deps` |
| `SetWorkDir` | `id`, `work_dir` |
| `SetCommand` | `id`, `command` |
| `SetHost` | `id`, `host_id` |
| `AddTemplate` | `template` |
| `UpdateTemplate` | `template` |
| `RemoveTemplate` | `id` |
| `AddHost` | `host` |
| `RemoveHost` | `id` |
| `InstallHost` | `id` |
| `SudoAuth` | `password` |
| `Shutdown` | — |

### Eventos (Daemon → TUI)

| Tipo | Campos relevantes |
|------|------------------|
| `AuthOK` | — |
| `StateSnapshot` | `tasks`, `templates`, `hosts`, `host_status`, `pool_size` |
| `TaskUpdate` | `task` |
| `LogLine` | `task_id`, `line` (stdout+stderr fusionados vía pty, puede traer ANSI) |
| `HostStatus` | `host_id`, `host_status` map, `msg` |
| `SudoStatus` | `sudo_status` (`ok`/`required`/`unavailable`/`failed`) |
| `Error` | `msg` |

---

## Estrategias de progreso

| Estrategia | Cuándo se usa |
|-----------|---------------|
| `ProgressCmd` | Comandos coreutils conocidos cuando `progress` está en PATH |
| `ProcIORead(total)` | Fallback general; total auto-detectado del archivo de input más grande |
| `ProcIOWrite(total)` | Configurable por tarea |
| `FileGrowth(path, total)` | Configurable por tarea |
| `StdoutRegex(pattern, group)` | Configurable por tarea |
| `None` | Spinner puro |

Para pipelines sin archivos regulares (ej. `dd if=/dev/zero | dd of=/dev/null`), muestra bytes transferidos en tiempo real sin porcentaje.

---

## Decisiones de diseño

**`/proc/io` para progreso**: funciona con cualquier binario sin modificarlo; solo Linux. Usa `rchar`/`wchar` (syscalls totales) en lugar de `read_bytes`/`write_bytes` (solo disco) para capturar correctamente archivos cacheados en memoria.

**Herramienta `progress` del sistema**: para comandos coreutils conocidos se delega al binario `progress` que lee los file descriptors abiertos. Para pipelines, se sondean los procesos hijo via `/proc/<pid>/task/<pid>/children`.

**SIGSTOP/SIGCONT al process group**: pausa y reanuda todos los procesos del pipeline a la vez.

**DAG con DRAFT**: las tareas se definen y enlazan antes de comprometerse, permitiendo diseñar un pipeline completo y lanzarlo todo de golpe con `R`.

**Validación pre-commit**: en lugar de rechazar silenciosamente, muestra un modal con categorías (sintaxis, ejecutable, paths, variables de entorno, conflictos de salida) y deja al usuario decidir.

**`normalCmds()` como fuente única**: todas las acciones del modo normal están en `commands.go`. El handler de teclado y el menú `?` consumen la misma lista.

**Hub-and-spoke para remotos**: la TUI no sabe nada de remotos; solo habla con el daemon local. El daemon local actúa como proxy. Esto simplifica la TUI y centraliza el routing en un solo sitio.

**Cross-compilación en el install**: en lugar de requerir Go en el host remoto, el install detecta la arch remota (`uname -sm`) y cross-compila localmente con `CGO_ENABLED=0 GOOS=linux GOARCH=<arch>`. El binario resultante es completamente estático, sin dependencias de libc ni de Nix.

**Hosts en state.json**: sin archivos de configuración externos. Los hosts se gestionan desde la TUI (`H`) y se persisten en el mismo JSON que las tareas.

**Tema Eldritch dark**: colores hex en lipgloss — cursor naranja `#ff9e64`, acento púrpura `#a48cf4`, errores rojo-rosa `#f7768e`, running verde `#9ece6a`.

**Soporte sudo sin TTY**: el daemon no tiene terminal, así que usa `sudo -S -v` para autenticar (lee la contraseña de stdin). El check inicial es `sudo -v -n` (sin contraseña; solo válido si ya hay timestamp activo). Una goroutine de keep-alive llama a `sudo -v -n` cada 4 minutos para mantener vivo el timestamp mientras el daemon corre.

**El ticket de sudo del daemon nunca llega a las tareas — por eso existe el askpass helper**: el daemon arranca con `Setsid: true` (`cmd/moonshell/main.go`), o sea que no tiene tty en absoluto, nunca. Cada tarea es además un proceso nuevo (`exec.Run`). El cacheo de credenciales de sudo se resuelve por tty o por la identidad del proceso que autenticó — ninguno de los dos aplica acá, así que el `sudo -S -v` que corre el daemon nunca es visible para el `sudo` que corre dentro de una tarea, sin importar si el usuario autenticó por la TUI o no. Solución: `handleSudoAuth` retiene la contraseña en memoria (`Daemon.sudoPassword`, protegida por `sudoMu`, se limpia si el keep-alive falla) mientras `sudoStatus == SudoOK`; el daemon escribe un script `~/.cache/moonshell/askpass.sh` al arrancar (`writeAskpassScript`, regenerado en cada arranque, apunta al binario actual) que simplemente hace `exec moonshell askpass`; `exec.Run` pone `SUDO_ASKPASS=<ese script>` en el entorno de cada tarea. Cuando un `sudo` sin tty dentro de una tarea necesita contraseña, sudo detecta automáticamente `$SUDO_ASKPASS` (sin necesitar `-A` explícito) y lo invoca; `moonshell askpass` se conecta al socket Unix del daemon (`CmdAskpassGet` → `EvtAskpassPassword`) y devuelve la contraseña cacheada por stdout. Cualquier proceso local que ya pueda hablarle al socket del daemon tiene control total de todos modos (puede mandar tareas `sudo` directamente), así que esto no amplía el límite de confianza existente.

**pty real para las tareas, no pipes**: antes stderr se coloreaba siempre como "error" en la TUI, lo cual era engañoso (`nix-collect-garbage` y muchas otras herramientas mandan su progreso normal ahí por convención). En vez de intentar adivinar mejor, `exec.Run` abre un pty (`github.com/creack/pty`) y le asigna `cmd.Stdout`/`cmd.Stderr` al mismo lado esclavo — la tarea ve una terminal real (`isatty()` da true) y emite sus propios colores/redibujados de progreso como lo haría para un humano. Como una terminal real no distingue stdout de stderr, el stream queda fusionado — `tasklog.Writer`/`Evt.LogLine`/`widget.RenderLogLine` perdieron la noción de stream/tags `[out]`/`[err]` en consecuencia; `RenderLogLine` ahora es casi la identidad (línea tal cual + reset final para que un color sin cerrar no se filtre a la UI). `cmd.Stdin` se deja sin conectar a propósito para que una tarea que intente leer stdin falle rápido en vez de colgarse. El pty traduce `\n`→`\r\n`; `tasklog.Writer` recorta el `\r` colgante antes de guardar/emitir cada línea (el archivo en disco sí guarda los bytes crudos).

**Invariante del event loop**: `handleEvent` debe terminar siempre con `tea.Batch(extra, WaitForEvent(m.scanner))`. Un `return` anticipado sin `WaitForEvent` rompe la cadena del scanner permanentemente y deja de procesar eventos del daemon. Para acciones que necesitan un `tea.Cmd` extra (p.ej. `Focus()`), se usa la variable `var extra tea.Cmd` y se combina al final: `return m, tea.Batch(extra, WaitForEvent(m.scanner))`.

**`modalRefresh` para modales en vivo**: los modales que necesitan actualizarse al llegar eventos (p.ej. el host picker mientras se instala) registran un callback `m.modalRefresh = func(m *Model) { ... }`. El callback se invoca en cada `StateSnapshot`, pero solo si `m.mode == modeChoice` — evita reabrirlo después de que el usuario lo ha cerrado.

**`widget.Scroll` para scroll anclado al fondo**: el panel de log y el log de debug usan `tuikit/widget.Scroll`. El offset 0 significa "siguiendo el final"; valores mayores congelan la vista. `AdjustForNewLines(n)` incrementa el offset cuando el usuario está desplazado para que la vista congelada no salte. `Clamp` se llama inmediatamente después de `Up()` para evitar sobre-scroll; `Window()` también llama a `Clamp` internamente.

**Dependencias huérfanas en el editor de deps**: si una tarea tiene en `DependsOn` un ID que ya no existe, `depEditorList()` genera una entrada `depEntry{task: nil, id: orphanID}` que se muestra al principio de la lista en rojo como `<deleted abcd1234…>`. El usuario puede deseleccionarla para limpiar la referencia rota.

**Tareas heredan alias/funciones/PATH del shell interactivo, sin que moonshell entienda ninguna config**: `resolveShell` (`exec/exec.go`) no usa `$SHELL` como fuente principal — es una foto fija tomada cuando el daemon arrancó y se queda obsoleta en un proceso de larga duración — sino `getent passwd $UID` (lo mismo que usa `login`/`chsh`), con `$SHELL` y `/bin/sh` como fallback (nunca `/bin/bash`: no existe en NixOS). `shellArgs` invoca bash/zsh con `-i -l` para que la tarea arranque igual que una terminal normal del usuario (rc + login), sin importar si los alias viven en un `.zshrc` plano o en un symlink generado por home-manager a `/nix/store`. Sin terminal de control, `bash -i` imprime dos avisos de job control a stderr en cada arranque; `bashNoiseFilter` los descarta mirando solo las 2 primeras líneas del stream. `zsh -i -l` no genera ese ruido. Verificado end-to-end: un alias definido solo en la config de zsh (vía home-manager) se resuelve correctamente dentro de una tarea real ejecutada por el daemon.

**`CmdSetPool` sin broadcast**: `Scheduler.SetPoolSize` solo notifica a los clientes si el nuevo tamaño promueve alguna tarea `QUEUED` — con la cola vacía (el caso típico de ajustar el pool de antemano), nada avisaba y la TUI se quedaba mostrando el valor viejo tras pulsar `P`. Único caso del switch de `dispatch` que mutaba estado global sin `d.broadcastState()` explícito; ya corregido.

**Templates inalcanzables con cero guardados**: `t` (usar template) estaba oculto del menú `?` hasta tener al menos uno guardado, a diferencia de `H` (hosts), que siempre se muestra — sin templates no había forma de llegar a gestionarlos. Ahora `t` es siempre visible y se agregó `M` como atajo directo al manager (antes solo alcanzable como `t` → `M` interno → elegir uno), con mensaje explícito cuando la lista está vacía.

**Bug real detrás de "no veo las opciones"**: el fix anterior no era suficiente — el menú `?` cerraba cualquier submenú que abriera (edit, delete, manage templates, remote hosts) apenas se abría, porque su wrapper decidía cerrar el menú comprobando "¿sigue en modo choice?", y todo submenú también es modo choice. Reproducido con un pty real (`pexpect`) contra el binario compilado. Fix: comparar el título del modal antes/después en vez del modo — un submenú siempre cambia el título.

---

## Pendiente

### Remoto (prioridad)
- Confirmar y resolver por qué el daemon en Ubuntu 24.04 no levanta el puerto (firewall UFW, path de datos, detach del proceso)
- Probar el flujo completo: añadir tarea con host, commit, ver en TUI, logs en tiempo real desde remoto
- Reconexión automática cuando cae un daemon remoto

### Futuro
- Timeout y retry por tarea (campos ya están en el modelo)
- Estrategia `StderrRegex` (wget, curl emiten progreso por stderr)
- Limpieza automática de logs antiguos
- Comando `moonshell history` para ver tareas completadas
- Soporte Windows/macOS para el cliente TUI (el daemon siempre Linux)
