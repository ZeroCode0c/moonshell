# moonshell — Especificación técnica

> Documento interno de diseño (solo en español por ahora). La documentación de uso está en el [README](../README.es.md).

## 1. Visión

Gestor de tareas de shell con TUI. Permite componer grafos de comandos (DAG), ejecutarlos con control total (pausa, cancel, reorden), ver su progreso en tiempo real y monitorear la salida en streaming. Las tareas corren en un daemon en segundo plano; la TUI es solo una vista que puede cerrarse y reabrirse sin afectar la ejecución.

---

## 2. Modelo de datos

### Task

```go
type Task struct {
    ID          string
    Name        string            // etiqueta legible; default: primeras chars del comando
    Command     string            // string de shell, ejecutado via $SHELL -c
    Shell       string            // override; default: $SHELL o /bin/bash
    WorkDir     string            // directorio de trabajo; default: CWD del daemon
    Env         map[string]string // variables de entorno adicionales
    DependsOn   []string          // IDs de tareas de las que depende
    ProgressCfg *ProgressCfg      // estrategia explícita; nil = auto-detección
    OnFail      FailPolicy        // "block_dependents" | "skip_dependents"
    HostID      string            // "" = local; ID del host remoto

    // Estado de ejecución (solo lectura fuera del scheduler)
    Status     Status
    StartedAt  time.Time
    FinishedAt time.Time
    LogPath    string
    Progress   float64       // -1 = desconocido; 0.0–1.0 = porcentaje
    BytesDone  int64
    BytesTotal int64         // -1 = desconocido
    Speed      int64         // bytes/s
    ETA        time.Duration
    ErrMsg     string
}

type ProgressCfg struct {
    Strategy string  // "proc_io_read" | "proc_io_write" | "file_growth"
                     // | "stdout_regex" | "stderr_regex" | "none"
    Total    int64   // para proc_io_* y file_growth
    Path     string  // para file_growth
    Pattern  string  // para *_regex
    Group    int     // para *_regex
}
```

### Template

```go
type Template struct {
    ID      string
    Name    string
    Command string
    WorkDir string
    Shell   string
    Env     map[string]string
}
```

Templates persisten en `state.json` junto con las tareas y el pool size.

---

## 3. Ciclo de vida y estados

```
DRAFT → QUEUED → RUNNING → DONE
                          ↘ FAILED
        ↓
      BLOCKED → QUEUED  (cuando todas las deps pasan a DONE)
             ↘ SKIPPED  (si dep falla y policy=skip_dependents)

  Desde RUNNING:
    RUNNING → PAUSED → RUNNING
    RUNNING → CANCELLED
    PAUSED  → CANCELLED

  Reset explícito (tecla b):
    DONE / FAILED / CANCELLED / SKIPPED / QUEUED / BLOCKED → DRAFT

  Al reiniciar el daemon:
    RUNNING / PAUSED → INTERRUPTED  (estado terminal de historial)
```

| Estado | Significado |
|--------|-------------|
| `DRAFT` | Definida pero no comprometida. El scheduler la ignora. |
| `BLOCKED` | Comprometida; tiene dependencias sin terminar. |
| `QUEUED` | Lista para correr; espera slot en el pool. |
| `RUNNING` | Proceso activo. |
| `PAUSED` | Proceso suspendido (SIGSTOP al process group). |
| `DONE` | Completada con exit code 0. |
| `FAILED` | Completada con exit code ≠ 0. |
| `SKIPPED` | Una dependencia falló y `on_fail = skip_dependents`. |
| `CANCELLED` | Terminada explícitamente por el usuario (tarea se mantiene en la lista). |
| `INTERRUPTED` | Estaba activa cuando el daemon se detuvo. |

### Transiciones DRAFT → activo

- `r` sobre una tarea `DRAFT`: la compromete individualmente.
- `R` global: compromete todas las `DRAFT` del grafo de una vez.
- Una tarea puede permanecer en `DRAFT` indefinidamente mientras otras del mismo grafo corren.

---

## 4. DAG

### Scheduling

```
ready_to_run = tareas donde:
  status == QUEUED
  AND todas las tareas en depends_on tienen status == DONE

on tarea T → DONE:
  para cada D que depende de T:
    si todas las deps de D son DONE → D pasa a QUEUED
    // si D es DRAFT, no hace nada

on tarea T → FAILED:
  para cada D que depende de T:
    si D.on_fail == block_dependents → D queda BLOCKED permanentemente
    si D.on_fail == skip_dependents  → D pasa a SKIPPED
```

### Detección de ciclos

El editor de dependencias ejecuta una búsqueda DFS desde el nodo candidato para verificar si alcanzaría el nodo que se está editando. Las dependencias que crearían un ciclo se muestran con `[⊘]` y no pueden seleccionarse.

---

## 5. Ejecución de procesos

```go
cmd := exec.Command(shell, shellArgs(shell, task.Command)...)
cmd.Dir  = task.WorkDir
cmd.Env  = append(os.Environ(), taskEnvPairs...)
cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
```

El shell a usar lo decide `resolveShell` (prioridad: `task.Shell` explícito → shell de login del usuario vía `getent passwd $UID` → `$SHELL` → `/bin/sh` como último recurso — nunca `/bin/bash` hardcodeado, que no existe en NixOS). Se consulta `getent` en vez de confiar solo en `$SHELL` porque el daemon es de larga duración: su entorno se fija en el momento en que arrancó y no se actualiza si el usuario cambia de shell o edita su config después — `getent` es la misma fuente que usa `login`/`chsh`, así que siempre está al día.

`shellArgs` añade `-i -l` para bash/zsh: sin eso, `$SHELL -c "cmd"` corre "en limpio" sin cargar ni los archivos interactivos (`~/.zshrc`) ni los de login (`~/.zprofile`, `/etc/profile`, session-vars de home-manager), así que alias, funciones y cambios de PATH no existen y una tarea que funciona perfecto tecleada a mano falla con "command not found" al lanzarla desde moonshell. Esto es agnóstico de cómo estén definidos esos alias — dotfiles planos, home-manager (symlinks a `/nix/store`), oh-my-zsh, lo que sea: `-i -l` simplemente hace que el shell arranque exactamente como lo haría una terminal normal del usuario en esa máquina, sin que moonshell necesite entender ni leer ningún archivo de configuración. Sin terminal de control (siempre el caso aquí), `bash -i` imprime dos líneas de aviso de job control a stderr; `wrapBashStartupNoise` las filtra (solo mira las 2 primeras líneas del stream, luego se vuelve passthrough puro) para que no aparezcan como falsos errores en el log de cada tarea con bash. `zsh -i -l` no genera ese ruido.

`Setpgid: true` crea un process group propio. Todas las señales se envían al grupo entero:

```go
// pause:   syscall.Kill(-pgid, syscall.SIGSTOP)
// resume:  syscall.Kill(-pgid, syscall.SIGCONT)
// cancel:  syscall.Kill(-pgid, syscall.SIGKILL)
```

Esto garantiza que `bash -c "tar cf - src | zstd > dst"` — tar y zstd — reciben la señal.

### I/O — pty real, un solo stream

```
cmd.Stdout = cmd.Stderr = <pty slave>   (github.com/creack/pty)
ptmx (master) → tasklog.Writer          (archivo en disco + callbacks por línea)
```

La tarea corre detrás de un pty, no de pipes planos. Motivo: un programa decide si emite sus propios colores ANSI / redibujados de progreso mirando `isatty(stdout)`, que con un pipe da falso — así que antes las tareas siempre veían texto plano sin color, aunque la herramienta lo hubiera dado con gusto a un humano corriéndola a mano. Con un pty real eso ya no pasa: la tarea ve una terminal de verdad y se comporta como tal, colores incluidos.

Efecto colateral inevitable: stdout y stderr comparten el mismo fd del lado esclavo — así funciona una terminal real, no hay forma de mantenerlos "separados" una vez que ambos apuntan al mismo dispositivo tty. Por eso `tasklog.Writer` y `Evt.LogLine` ya no distinguen stream (no hay tags `[out]`/`[err]`; antes stderr se coloreaba como "error" aunque muchísimas herramientas — `nix-collect-garbage` entre ellas — mandan su progreso normal ahí por convención, lo cual era engañoso). `cmd.Stdin` se deja sin conectar (→ `/dev/null`, EOF inmediato) a propósito: conectarlo también al pty haría que una tarea que intenta leer stdin (p.ej. un prompt de confirmación) se cuelgue para siempre en vez de fallar rápido, ya que nadie puede tipear nada en un daemon sin cabeza.

El pty traduce `\n` → `\r\n` en la salida (ONLCR, comportamiento normal de terminal) — `tasklog.Writer` recorta el `\r` colgante de cada línea antes de guardarla/emitirla (el archivo en disco sí guarda los bytes crudos, `\r` incluido). `widget.RenderLogLine` ya no colorea por stream: devuelve la línea tal cual (con los códigos ANSI del programa, si los trae) más un reset al final, para que un color sin terminar no se filtre a lo que la TUI dibuje después.

Si la estrategia de progreso es `StdoutRegex`, el stream fusionado pasa además por un `lineFeedWriter` que alimenta el parser de líneas (usa `bytes.IndexAny("\n\r")` para capturar progreso de herramientas que usan `\r` como 7z o rar).

---

## 6. Progreso

### Interface

```go
type Strategy interface {
    // Llamado cada 500ms mientras la tarea está RUNNING.
    // done=-1 o total=-1 significa desconocido.
    Measure(pid int) (done, total int64)
}
```

### Implementaciones

| Tipo | Descripción |
|------|-------------|
| `ProgressCmd` | Llama al binario `progress -p <pid>` del sistema. Sonda también los hijos directos del proceso (necesario para pipelines donde bash no hace el I/O). Si `progress` no encuentra archivos regulares (pipelines de `/dev/zero`, etc.), hace fallback a `rchar` del hijo con más lectura para mostrar bytes transferidos sin porcentaje. |
| `ProcIORead{Total}` | Lee `rchar` de `/proc/<pid>/io`. `Total` se auto-detecta del archivo de input más grande encontrado en los argumentos del comando. |
| `ProcIOWrite{Total}` | Lee `wchar` de `/proc/<pid>/io`. |
| `FileGrowth{Path, Total}` | `stat(path).Size()` vs total esperado. |
| `StdoutRegex{Pattern, Group}` | Parsea líneas de stdout **y stderr** con una regex. El grupo de captura debe ser un número entero (porcentaje 0–100). Sirve para herramientas que emiten progreso por cualquiera de los dos streams (`wget`, `ffmpeg`, `rsync --info=progress2`…). |
| `Composite{...}` | Prueba cada estrategia en orden; usa el primer resultado con `done >= 0`. |
| `None` | Siempre devuelve `(-1, -1)`. |

### Auto-selección de estrategia

Cuando `ProgressCfg` es `nil`, `buildStrategy` decide:

1. Si `progress` está en PATH **y** el ejecutable del comando está en el conjunto de coreutils conocidos (`cp`, `mv`, `dd`, `tar`, `rsync`, `gzip`, `bzip2`, `xz`, `zstd`, `cat`, `sort`, `split`, `sha*sum`, `gpg`, `zip`, `7z`, …) → `ProgressCmd{}`
2. Si el comando tiene argumentos que son archivos existentes → `ProcIORead{Total: tamaño_máximo}`
3. Si no → `ProcIORead{Total: -1}` (muestra bytes sin porcentaje)

### Hijos de proceso (pipelines)

Para `bash -c "cmd1 | cmd2"`, bash permanece vivo como padre. `ProgressCmd.Measure` obtiene los hijos via `/proc/<pid>/task/<pid>/children` (con fallback a escanear `/proc/*/status`) y pasa todos los PIDs a `progress`.

### Display en la TUI

| Condición | Renderizado |
|-----------|-------------|
| `Progress` ∈ [0, 1] | `████░░░░  67%` con barra proporcional |
| `Progress == -1` y `BytesDone > 0` | `░░░░░░░░ 234MB` (barra vacía + bytes) |
| `Progress == -1` y `BytesDone ≤ 0` | `············  ···` (indicador de actividad) |
| `DONE` | `████████████ 100%` |
| `FAILED` | `FAILED` en rojo |
| `BLOCKED` | `BLOCKED` en gris |

---

## 7. Logs

### Por tarea

```
~/.cache/moonshell/logs/<task-id>-<unix-timestamp>.log
```

Formato — cada línea tiene prefijo de stream:
```
[out] línea de stdout
[err] línea de stderr
```

El `LogWriter` escribe en tiempo real. Al mismo tiempo notifica al scheduler vía callback, que retransmite como evento al cliente TUI conectado.

### Ring buffer en memoria

`tasklog.RingBuffer` mantiene las últimas N líneas para que la TUI pueda mostrarlas sin leer del disco en cada reconexión.

---

## 8. Daemon

### Rutas

```
~/.cache/moonshell/
  daemon.sock   — Unix socket
  state.json    — estado persistente (tareas + templates + pool size)
  logs/         — logs por tarea
  daemon.log    — log de debug del daemon (solo con --debug)
```

### Arranque automático

Si la TUI arranca y no hay daemon: lo lanza en segundo plano. Si ya existe: se conecta directamente.

### Protocolo (JSON lines over Unix socket)

**TUI → Daemon:**

```json
{ "type": "Auth",           "token": "<secreto>" }
{ "type": "Subscribe" }
{ "type": "GetState" }
{ "type": "AddTask",        "task": { ... }, "host_id": "h1" }
{ "type": "CommitTask",     "id": "abc123" }
{ "type": "CommitAll" }
{ "type": "PauseTask",      "id": "abc123" }
{ "type": "ResumeTask",     "id": "abc123" }
{ "type": "CancelTask",     "id": "abc123" }
{ "type": "ResetTask",      "id": "abc123" }
{ "type": "RemoveTask",     "id": "abc123" }
{ "type": "MoveUp",         "id": "abc123" }
{ "type": "MoveDown",       "id": "abc123" }
{ "type": "SetPool",        "size": 3 }
{ "type": "SetDeps",        "id": "abc123", "deps": ["def456"] }
{ "type": "SetWorkDir",     "id": "abc123", "work_dir": "/ruta" }
{ "type": "SetCommand",     "id": "abc123", "command": "nuevo cmd" }
{ "type": "SetHost",        "id": "abc123", "host_id": "h1" }
{ "type": "AddTemplate",    "template": { ... } }
{ "type": "UpdateTemplate", "template": { ... } }
{ "type": "RemoveTemplate", "id": "abc123" }
{ "type": "AddHost",        "host": { ... } }
{ "type": "RemoveHost",     "id": "h1" }
{ "type": "InstallHost",    "id": "h1" }
{ "type": "SudoAuth",       "password": "<contraseña>" }
{ "type": "Shutdown" }
```

**Daemon → TUI:**

```json
{ "type": "AuthOK" }
{ "type": "StateSnapshot", "tasks": [...], "templates": [...], "hosts": [...], "host_status": {...}, "pool_size": 3 }
{ "type": "TaskUpdate",    "task": { ... }, "pool_size": 3 }
{ "type": "LogLine",       "task_id": "abc123", "line": "..." }  // stdout+stderr fusionados (pty), puede traer ANSI
{ "type": "HostStatus",    "host_id": "h1", "host_status": {"h1": "connected"}, "msg": "..." }
{ "type": "SudoStatus",    "sudo_status": "ok" }
{ "type": "Error",         "msg": "..." }
```

`StateSnapshot` se emite: al conectarse (`Subscribe`), en respuesta a `GetState`, y tras cualquier cambio de estado de tarea o template. El evento `SudoStatus` se emite al conectarse (replay del último estado conocido) y cada vez que cambia el estado de sudo (inicial, tras autenticación, tras keep-alive fallido).

### Persistencia

`state.json` se reescribe en cada transición de estado. Contiene todas las tareas (incluidas terminadas, para historial), todos los templates y el pool size.

Al reiniciar:
- `DRAFT`, `BLOCKED`, `QUEUED`: se restauran tal cual.
- `RUNNING`, `PAUSED`: pasan a `INTERRUPTED`.
- `DONE`, `FAILED`, `CANCELLED`, `SKIPPED`, `INTERRUPTED`: solo historial.
- `Templates`: se restauran todos.

---

## 9. TUI

### Layout principal

```
┌─ moonshell ── pool:2 ── run:1  paused:0  blocked:1  queued:0  draft:1 ──────┐
│   #  STATUS       TASK                        DEPS   PROGRESS         SPEED  ETA  │
│  ─────────────────────────────────────────────────────────────────────────────── │
│   1  done         cp -r /src /dst              --    ████████████ 100%            │
│▶  2  running      tar czf backup.tar.gz /docs  --    ████████░░░░  67% 45MB  0:12 │
│   3  blocked      ./configure && make          #2    BLOCKED                      │
│  ╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌ │
│   4  draft        make install                 #3    ·············               │
│  ─────────────────────────────────────────────────────────────────────────────── │
│  [j/k] navigate  [J/K] reorder  [?] menu                                         │
└───────────────────────────────────────────────────────────────────────────────────┘
```

Un separador visual `╌` divide las tareas comprometidas de las `DRAFT`. El footer en modo normal muestra solo la navegación y el acceso al menú; el resto de acciones viven en `?`.

### Panel de log (tecla `l`)

Split vertical. La mitad derecha muestra stdout + stderr en streaming de la tarea seleccionada.

```
┌── lista ──────────────┬── LOG: tar czf backup… ───────────────────────────────┐
│  2  running  tar czf  │  opt/app/bin/server                                   │
│▶ 3  blocked  make     │  opt/app/lib/libfoo.so.1                              │
│  4  draft    install  │  [err] tar: removing leading / from member names      │
└───────────────────────┴───────────────────────────────────────────────────────┘
```

- Líneas `[out]` en blanco/gris claro (`#cdd6f4`).
- Líneas `[err]` en naranja (`#ff9e64`).
- `<` / `>` desplazan el panel 3 líneas arriba/abajo. El header muestra `↑N` cuando no se está al final.
- El scroll se ancla al fondo (offset=0 sigue el streaming en vivo). `AdjustForNewLines` mantiene congelada la vista cuando llegan líneas nuevas.
- `c` copia el log completo al portapapeles mediante `wl-copy`.

### Vista DAG (tecla `g`)

Overlay centrado con el grafo de dependencias. Nodos con estado por color. Ver `tui/dagview.go`.

### Sistema de comandos (`tui/commands.go`)

`normalCmds() []UICmd` es la fuente única de verdad para todas las acciones del modo normal:

```go
type UICmd struct {
    Key    string
    Label  string
    Danger bool
    Exec   func(m *Model) tea.Cmd
}
```

- `updateNormal` hardcodea solo navegación (`j/k/J/K`) y apertura de menú (`?`). Para el resto, itera `normalCmds()` y ejecuta el `Exec` que coincida con la tecla pulsada.
- `openMenuModal` convierte `normalCmds()` directamente en `choiceItem[]`, incluyendo separadores. Si `Exec` no cambia el modo (acción instantánea), el menú se cierra automáticamente volviendo a `modeNormal`.

Esto garantiza que el menú `?` siempre refleje exactamente las acciones disponibles por teclado directo.

### Modales

| Modal | Modo | Apertura | Descripción |
|-------|------|----------|-------------|
| **Menú unificado** | `modeChoice` | `?` | Menú contextual con todas las acciones; filtra según estado de la tarea seleccionada |
| **Edición** | `modeChoice` | `m` → `?` | Sub-menú: editar comando (`e`), workdir (`w`), dependencias (`A`) |
| **Editor de deps** | `modeDep` | `A` o desde edición | Lista de tareas con checkbox; detecta y marca ciclos con `[⊘]` |
| **Workdir** | `modeWorkDir` | `w` o desde edición | Input prellenado; valida existencia antes de guardar; avisa si no existe |
| **Editar comando de tarea** | `modeEditCmd` | desde edición | Input prellenado con el comando actual |
| **Confirmar eliminación** | `modeChoice` | `d` → `?` | Pide confirmación; bloque rojo si tiene dependientes |
| **Advertencias pre-commit** | `modeWarn` | `r` / `R` con problemas | Lista de advertencias; `↵` fuerza ejecución, `esc` cancela |
| **Error** | `modeError` | `e` → `?` | Muestra el mensaje de error completo |
| **DAG** | `modeDAG` | `g` → `?` | Overlay del grafo de dependencias |
| **Pool size** | `modePool` | `P` → `?` | Input numérico; tanto `↵` como `esc` guardan |
| **Template picker** | `modeChoice` | `t` → `?` (siempre visible, incluso con 0 templates) | Tabla nombre + comando; seleccionar crea tarea DRAFT; `M` abre el manager |
| **Template manager** | `modeChoice` | `M` → `?` (directo) o desde picker | Tabla nombre + comando; seleccionar abre acciones del template; mensaje explícito si no hay templates aún |
| **Acciones de template** | `modeChoice` | desde manager | `n` renombrar, `e` editar comando, `d` eliminar; `esc` vuelve al manager |
| **Nombre de template** | `modeTemplateName` | `T` o desde acciones | Input de texto para el nombre del template |
| **Comando de template** | `modeTemplateEditCmd` | desde acciones (`e`) | Input prellenado con el comando actual del template |
| **Sudo** | `modeSudo` | `S` (solo si sudo es necesario o falló) | Input enmascarado (EchoPassword); envía `SudoAuth`; badge en header indica estado |

### Teclado completo

| Tecla | Contexto | Acción |
|-------|----------|--------|
| `↑` / `k` | Normal | Cursor arriba |
| `↓` / `j` | Normal | Cursor abajo |
| `K` / `J` | Normal | Reordenar tarea arriba / abajo |
| `a` | Normal | Añadir tarea nueva (DRAFT) |
| `r` | Normal (draft/blocked) | Commit tarea seleccionada |
| `R` | Normal | Commit todas las DRAFTs |
| `b` | Normal (terminal/queued/blocked) | Reset a DRAFT |
| `x` | Normal (running/paused) | Cancelar tarea (mantiene en lista) |
| `p` | Normal (running/paused) | Pausa / Resume |
| `m` | Normal | Modal de edición |
| `w` | Normal | Editar workdir directamente |
| `A` | Normal | Abrir editor de dependencias |
| `y` | Normal | Duplicar tarea seleccionada |
| `d` | Normal | Eliminar tarea (con confirmación) |
| `T` | Normal | Guardar tarea actual como template |
| `t` | Normal | Abrir template picker (usar uno existente) |
| `M` | Normal | Abrir template manager directo (renombrar/editar/eliminar) |
| `S` | Normal (sudo requerido/fallido) | Abrir modal de autenticación sudo |
| `P` | Normal | Cambiar tamaño del pool |
| `D` | Normal | Ver log de debug del daemon |
| `l` | Normal | Toggle panel de log (split-view) |
| `<` | Normal (log visible) | Scroll log 3 líneas arriba |
| `>` | Normal (log visible) | Scroll log 3 líneas abajo |
| `c` | Normal | Copiar log al portapapeles (`wl-copy`) |
| `e` | Normal (tarea con error) | Ver error completo |
| `g` | Normal | Overlay DAG |
| `?` | Normal | Menú contextual unificado |
| `q` | Normal / menú | Salir TUI (daemon sigue corriendo) |
| `Q` | Normal / menú | Salir TUI y detener daemon |
| `esc` | Cualquier modal | Cerrar / volver al anterior / cancelar input |
| `↵` | Modales con input | Confirmar |
| `↑↓` / `k/j` | `modeChoice` | Navegar items (salta separadores y cabeceras) |
| `↑↓` | `modeDep` | Navegar lista de tareas |
| `↵` / `space` | `modeDep` | Toggle dependencia |

---

## 10. Validación pre-commit

Al ejecutar `r` o `R`, antes de comprometer cada tarea `DRAFT` se ejecutan estas comprobaciones:

| Categoría | Comprobación |
|-----------|-------------|
| `syntax` | `bash -n -c "<comando>"` — sintaxis de shell válida |
| `cmd` | `exec.LookPath` del primer token (omite builtins y prefijos transparentes como `sudo`, `env`, `nice`); si falla, antes de advertir se le pregunta al shell resuelto (`command -v`, misma invocación `-i -l` que usa la ejecución real) por si es un alias o función — evita falsos positivos con alias como los de home-manager |
| `path` | Los argumentos que parecen rutas y no empiezan por `-` deben existir en el sistema de archivos |
| `env` | Variables `$VAR` referenciadas en el comando que no están en el entorno ni en `task.Env` |
| `output` | Conflictos de ruta de salida entre tareas del mismo grafo |

Si hay advertencias, se muestra `modeWarn` con las categorías coloreadas. El usuario puede forzar la ejecución con `↵` o cancelar con `esc`.

---

## 11. Estructura de paquetes

```
moonshell/
  cmd/moonshell/
    main.go           — entry point
  daemon/
    daemon.go         — loop principal, acepta conexiones
    proto.go          — Cmd, Evt, constantes de comandos y eventos
    sudo.go           — checkSudo (sudo -v -n), authSudo (sudo -S -v), keepSudoAlive
    sudoctl.go        — orquestación: retiene password mientras SudoOK, writeAskpassScript
  scheduler/
    scheduler.go      — pool, scheduling, gestión de templates
    dag.go            — dagReady, dagPropagate
  exec/
    exec.go           — Run(), Handle (pause/resume/kill), observe()
  progress/
    strategy.go       — interface Strategy, LineFeeder
    procio.go         — ProcIORead, ProcIOWrite, FileGrowth, FileSize
    cmd.go            — ProgressCmd, childPIDs, parseUnit, IsAvailable
    regex.go          — StdoutRegex
    composite.go      — Composite
  store/
    model.go          — Task, Template, Status, ProgressCfg, FailPolicy, State
    store.go          — Load, Save
  tasklog/
    writer.go         — NewWriter, Writer (io.WriteCloser)
    ring.go           — RingBuffer
  tuikit/
    commands/
      commands.go     — Cmd[M], Set[M]: registro genérico de acciones
    layout/
      layout.go       — Width, Truncate, PadRight, HRule, Box
    modal/
      modal.go        — Item, renderizado genérico de modales choice
    theme/
      eldritch.go     — constantes de color del tema Eldritch dark
    widget/
      progress.go     — barra de progreso reutilizable
      scroll.go       — Scroll: offset anclado al fondo, Window/Clamp/AdjustForNewLines
  tui/
    model.go          — Model, modos, Update, handlers por modo
    view.go           — View, renderRow, renderProgress, modales (tema Eldritch)
    keys.go           — keyMap con todas las teclas
    commands.go       — UICmd, normalCmds() — fuente única de acciones normales
    validate.go       — validateTask, checkSyntax, checkExecutable,
                        checkEnvVars, CheckOutputConflicts
    dagview.go        — renderDAG
    client.go         — cliente Unix socket, reconexión
```

---

## 12. Decisiones de diseño

**`rchar` en lugar de `read_bytes`**
`read_bytes` solo cuenta I/O real de disco; para archivos en page cache devuelve 0. `rchar` cuenta todas las llamadas `read()`, incluyendo las que se sirven desde caché, lo que da progreso real para archivos ya cacheados.

**Herramienta `progress` del sistema**
Para los comandos que `progress` conoce (coreutils), proporciona porcentaje exacto leyendo los file descriptors abiertos del proceso via `/proc`. Se usa `progress -p <pid>` en modo one-shot y se llama cada 500 ms desde el observer. Para pipelines, se incluyen también los PIDs de los hijos directos.

**SIGSTOP al process group, no al PID**
`bash -c "tar cf - src | zstd > dst"` crea varios procesos. Usar `-pgid` en la señal los pausa y reanuda todos a la vez.

**DRAFT como estado explícito**
Permite definir un pipeline completo con dependencias antes de lanzar nada, facilitando la revisión del grafo antes de comprometer (`R` global).

**Validación como advertencia, no bloqueo**
Los comandos con rutas inexistentes, variables no definidas o ejecutables no encontrados pueden ser válidos en contexto (p.ej. el archivo se crea en una tarea anterior). El sistema advierte pero no impide la ejecución.

**`normalCmds()` como fuente única**
Centralizar todas las acciones del modo normal en `commands.go` elimina la posibilidad de que el menú `?` y el teclado directo diverjan. Añadir una acción nueva solo requiere añadirla a `normalCmds()`; el resto del sistema la recoge automáticamente.

**`choiceItem.isSep` / `isHdr`**
El modal genérico `modeChoice` admite separadores visuales (`├───┤`) y filas de cabecera de columna (no seleccionables). La navegación los salta automáticamente. Esto permite mostrar tablas dentro del modal sin romper la interfaz de teclado.

**Invariante del event loop en `handleEvent`**
`handleEvent` debe terminar siempre con `return m, tea.Batch(extra, WaitForEvent(m.scanner))`. Un `return` sin `WaitForEvent` rompe la cadena del scanner y deja de procesar eventos del daemon. Si un caso necesita un `tea.Cmd` adicional (p.ej. `Focus()`), se asigna a `var extra tea.Cmd` y se combina al final con `tea.Batch`.

**`modalRefresh` para modales activos**
Los modales que necesitan actualizarse con eventos en vivo (p.ej. el host picker durante una instalación) registran `m.modalRefresh = func(m *Model) { ... }`. El callback se invoca en cada `StateSnapshot`, pero solo si `m.mode == modeChoice`; de lo contrario se ignoraría una reapertura fantasma del modal.

**Sudo sin TTY**
El daemon se ejecuta sin terminal. Se usa `sudo -v -n` para comprobar si el timestamp ya es válido (sin contraseña) y `sudo -S -v` para autenticar leyendo la contraseña de stdin. Una goroutine de keep-alive llama a `sudo -v -n` cada 4 minutos para mantener vivo el timestamp. El estado se propaga a todos los clientes conectados vía `SudoStatus`.

**Askpass helper — por qué el ticket de sudo del daemon no alcanza a las tareas**
El daemon arranca con `Setsid: true` (`cmd/moonshell/main.go:startDaemon`), así que no tiene tty en ningún momento de su vida. El cacheo de credenciales de `sudo` se resuelve por tty o por la identidad del proceso que autenticó; como cada tarea es además un proceso nuevo (`exec.Run`), ninguna de las dos formas de scoping puede hacer que el `sudo -S -v` del daemon sea visible para el `sudo` que corre dentro de una tarea — pasa lo mismo autenticado o no. Fix: `handleSudoAuth` retiene la contraseña en `Daemon.sudoPassword` (bajo `sudoMu`) mientras `sudoStatus == SudoOK`, y se limpia si el keep-alive detecta que el timestamp caducó. El daemon escribe `~/.cache/moonshell/askpass.sh` en cada arranque (`writeAskpassScript`, apunta siempre al binario actual vía `os.Executable()`) — un script trivial porque sudo invoca `$SUDO_ASKPASS` directo (execve, sin shell de por medio) con el prompt como argv[1], sin espacio para que nosotros le pasemos un subcomando; el script absorbe eso y siempre ejecuta `<binario> askpass`. `exec.Run` pone `SUDO_ASKPASS=<script>` en el entorno de toda tarea (si el script existe). Sudo usa automáticamente `$SUDO_ASKPASS` cuando no hay tty, sin necesitar `-A` explícito — confirmado empíricamente. `moonshell askpass` (`cmd/moonshell/main.go:runAskpass`) es un cliente de una sola pasada: conecta al socket Unix del daemon, manda `AskpassGet`, imprime la contraseña de la respuesta `AskpassPassword` a stdout. Cualquier proceso local que ya pueda hablarle al socket tiene control total del daemon de todos modos (puede mandar tareas `sudo` directamente), así que esto no amplía el límite de confianza existente.

**Dependencias huérfanas**
`depEditorList()` devuelve `[]depEntry{task *store.Task, id string}`. Si un ID en `DependsOn` no tiene tarea asociada, `task` es nil y la entrada se renderiza al inicio de la lista en rojo como `<deleted abcd1234…>`. Esto hace visible la referencia rota para que el usuario pueda desmarcarla.

**`widget.Scroll` anclado al fondo**
`tuikit/widget.Scroll` mantiene un offset desde el final (0 = siguiendo el final). `Window(total, visible)` devuelve los índices `[start, end)` y llama a `Clamp` internamente. `AdjustForNewLines(n)` incrementa el offset cuando el usuario está desplazado para estabilizar la vista congelada. Se llama a `Clamp` inmediatamente después de `Up()` para evitar sobre-scroll antes de que `Window` sea invocado.

**Resolución de shell sin depender de entender la config del usuario**
`exec/exec.go`'s `resolveShell` no confía en `$SHELL` como única fuente — ese env var es una foto fija tomada cuando el daemon arrancó, y el daemon vive mucho tiempo sin reiniciarse. En su lugar consulta `getent passwd $UID` (la misma fuente que usa `login`/`chsh`), con `$SHELL` y `/bin/sh` como fallbacks — nunca `/bin/bash` hardcodeado, que no existe en NixOS. `shellArgs` añade `-i -l` para bash/zsh, para que las tareas arranquen exactamente como una terminal normal del usuario (archivos interactivos + de login), sin que moonshell tenga que saber si los alias viven en un `.zshrc` plano, en un symlink generado por home-manager, o en cualquier otro mecanismo. Efecto secundario: sin terminal de control, `bash -i` imprime dos líneas de aviso de job control a stderr en cada arranque; `bashNoiseFilter` las descarta mirando solo las primeras 2 líneas del stream (después es passthrough puro, cero overhead y cero riesgo de comerse salida real más adelante). Verificado que `zsh -i -l` no genera ese ruido, así que el filtro solo se activa para bash.

**pty real para las tareas en vez de pipes**
Antes: `cmd.Stdout`/`cmd.Stderr` eran pipes planos, y todo lo que llegaba por stderr se coloreaba como "error" en la TUI aunque no lo fuera (`nix-collect-garbage` manda su progreso normal ahí, por ejemplo — la convención Unix habitual). El fix no fue "adivinar mejor" qué es error y qué no; fue dejar de necesitar adivinar: `exec.Run` abre un pty (`github.com/creack/pty`) y le asigna el lado esclavo a `cmd.Stdout` **y** `cmd.Stderr` — la tarea ve una terminal real, `isatty()` da true, y las herramientas emiten sus propios colores/redibujados de progreso tal como lo harían para un humano. Como en una terminal real no hay forma de mantener stdout/stderr "separados" una vez que comparten el mismo dispositivo tty, se fusionan en un solo stream — `tasklog.Writer`, `Evt.LogLine` y `widget.RenderLogLine` perdieron su noción de stream/tag `[out]`/`[err]` en consecuencia (`RenderLogLine` ahora solo devuelve la línea tal cual, con sus propios códigos ANSI si los trae, más un reset final para que un color sin cerrar no se filtre a la UI). `cmd.Stdin` se deja sin conectar a propósito (no también al pty): así una tarea que intenta leer stdin falla rápido (EOF) en vez de colgarse para siempre esperando una entrada que nadie puede dar en un daemon sin cabeza. El pty traduce `\n`→`\r\n` a la salida (ONLCR); `tasklog.Writer` recorta el `\r` colgante de cada línea antes de guardarla en memoria/emitirla (el archivo en disco sí guarda los bytes crudos). Se fija el tamaño del pty a 200×50 (`pty.Setsize`) porque uno recién abierto reporta 0×0, lo que puede confundir a herramientas que preguntan el ancho de terminal antes de formatear una barra de progreso.

**`CmdSetPool` debe hacer broadcast explícito**
`Scheduler.SetPoolSize` guarda el nuevo tamaño y llama a `schedule()`, pero `schedule()` solo dispara `notify()` (que es lo único que termina en un broadcast) si el nuevo tamaño efectivamente promueve alguna tarea `QUEUED` a `Running`. Sin nada en cola — el caso común de simplemente ajustar el pool de antemano — nada avisaba a los clientes conectados, así que la TUI seguía mostrando el valor viejo aunque el daemon ya tuviera el nuevo. `dispatch`'s caso `CmdSetPool` es el único mutador de estado global del switch que no llamaba a `d.broadcastState()` después (a diferencia de `CmdSetHost`, `CmdRemoveTemplate`, `CmdMoveUp`/`Down`, etc., que sí). Fix: `d.broadcastState()` explícito ahí también.

**Templates: descubribilidad, no solo funcionalidad**
Renombrar/editar/eliminar templates ya existía en código (`setupTemplateActions`), pero era inalcanzable en la práctica: la entrada `t` (usar template) del menú `?` estaba oculta por completo hasta tener al menos un template guardado — a diferencia de `H` (hosts remotos), que siempre aparece aunque `len(m.hosts)==0`. Con cero templates no había ninguna forma de llegar a gestionarlos. Fix: `t` ahora es siempre visible (mismo patrón que `H`), y se agregó `M` como entrada directa al manager (antes solo alcanzable como `t` → `M` interno → elegir uno). El manager además muestra un mensaje explícito ("No templates saved yet…") en vez de un modal casi vacío cuando la lista está vacía.

**Bug real (no solo de descubribilidad): el menú `?` cerraba cualquier submenú que abriera**
Tras el fix anterior, el usuario seguía sin poder llegar a rename/edit/delete de templates — el síntoma reportado ("no veo las opciones") no era de descubribilidad sino un bug de verdad, encontrado recién al reproducir la sesión completa con un pty real (`pexpect`) contra el binario compilado: pulsar `M` (o `m`, `d`, `t`, `H`…) directamente en modo normal funcionaba, pero pulsar la misma tecla *desde dentro del menú `?`* no. La causa: el wrapper `onSelect` de `openMenuModal` (`tui/model_choice.go`) decidía si debía cerrar el menú comprobando `if m.mode == modeChoice { m.mode = modeNormal }` tras ejecutar el `Exec` de la opción — pero *todo* submenú (editar, borrar, gestionar templates, gestionar hosts…) también deja `m.mode` en `modeChoice`, porque son pantallas del mismo tipo genérico. La condición no podía distinguir "Exec navegó a una pantalla nueva" de "Exec no tocó nada y el menú debe cerrarse", así que sobreescribía a `modeNormal` inmediatamente después de que el submenú se hubiera configurado, descartándolo antes del siguiente render. Afectaba a *toda* opción del menú `?` que abre una pantalla (`m`, `d`, `t`, `M`, `H`), no solo a templates — solo pasó desapercibido porque las teclas directas (fuera del menú `?`) sí funcionaban. Fix: comparar `choiceTitle` antes/después del `Exec`; los submenús siempre asignan un título nuevo, así que solo se resetea a `modeNormal` cuando el título quedó igual (es decir, cuando el `Exec` no navegó a ningún lado). Verificado con un `pexpect` que responde a las sondas OSC11/CSI6n de termenv y simula la secuencia real de teclas `? → M → 1` contra el daemon real.
