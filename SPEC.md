# ShellScheduler — Especificación técnica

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
    FailPolicy  FailPolicy        // "block_dependents" | "skip_dependents"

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
                     // | "stdout_regex" | "none"
    Total    int64   // para proc_io_* y file_growth
    Path     string  // para file_growth
    Pattern  string  // para stdout_regex
    Group    int     // para stdout_regex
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
cmd := exec.Command(shell, "-c", task.Command)
cmd.Dir  = task.WorkDir
cmd.Env  = append(os.Environ(), taskEnvPairs...)
cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
```

`Setpgid: true` crea un process group propio. Todas las señales se envían al grupo entero:

```go
// pause:   syscall.Kill(-pgid, syscall.SIGSTOP)
// resume:  syscall.Kill(-pgid, syscall.SIGCONT)
// cancel:  syscall.Kill(-pgid, syscall.SIGKILL)
```

Esto garantiza que `bash -c "tar cf - src | zstd > dst"` — tar y zstd — reciben la señal.

### I/O

```
cmd.Stdout → tasklog.Writer  (archivo en disco + callbacks por línea)
cmd.Stderr → tasklog.Writer  (archivo en disco + callbacks por línea)
```

Si la estrategia de progreso es `StdoutRegex`, stdout/stderr pasan además por un `lineFeedWriter` que alimenta el parser de líneas (usa `bytes.IndexAny("\n\r")` para capturar progreso de herramientas que usan `\r` como 7z o rar).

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
~/.local/share/shellscheduler/logs/<task-id>-<unix-timestamp>.log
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
~/.local/share/shellscheduler/
  daemon.sock   — Unix socket
  state.json    — estado persistente (tareas + templates + pool size)
  logs/         — logs por tarea
```

### Arranque automático

Si la TUI arranca y no hay daemon: lo lanza en segundo plano. Si ya existe: se conecta directamente.

### Protocolo (JSON lines over Unix socket)

**TUI → Daemon:**

```json
{ "type": "Subscribe" }
{ "type": "GetState" }
{ "type": "AddTask",        "task": { ... } }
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
{ "type": "AddTemplate",    "template": { ... } }
{ "type": "UpdateTemplate", "template": { ... } }
{ "type": "RemoveTemplate", "id": "abc123" }
{ "type": "Shutdown" }
```

**Daemon → TUI:**

```json
{ "type": "StateSnapshot", "tasks": [...], "templates": [...], "pool_size": 3 }
{ "type": "TaskUpdate",    "task": { ... }, "pool_size": 3 }
{ "type": "LogLine",       "task_id": "abc123", "stream": "out", "line": "..." }
```

`StateSnapshot` se emite: al conectarse (`Subscribe`), en respuesta a `GetState`, y tras cualquier cambio de estado de tarea o template.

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
┌─ shellscheduler ── pool:2 ── run:1  paused:0  blocked:1  queued:0  draft:1 ──────┐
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
| **Template picker** | `modeChoice` | `t` → `?` | Tabla nombre + comando; seleccionar crea tarea DRAFT; `M` abre el manager |
| **Template manager** | `modeChoice` | desde picker | Tabla nombre + comando; seleccionar abre acciones del template |
| **Acciones de template** | `modeChoice` | desde manager | `n` renombrar, `e` editar comando, `d` eliminar; `esc` vuelve al manager |
| **Nombre de template** | `modeTemplateName` | `T` o desde acciones | Input de texto para el nombre del template |
| **Comando de template** | `modeTemplateEditCmd` | desde acciones (`e`) | Input prellenado con el comando actual del template |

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
| `t` | Normal | Abrir template picker |
| `P` | Normal | Cambiar tamaño del pool |
| `l` | Normal | Toggle panel de log (split-view) |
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
| `cmd` | `exec.LookPath` del primer token (omite builtins y prefijos transparentes como `sudo`, `env`, `nice`) |
| `path` | Los argumentos que parecen rutas y no empiezan por `-` deben existir en el sistema de archivos |
| `env` | Variables `$VAR` referenciadas en el comando que no están en el entorno ni en `task.Env` |
| `output` | Conflictos de ruta de salida entre tareas del mismo grafo |

Si hay advertencias, se muestra `modeWarn` con las categorías coloreadas. El usuario puede forzar la ejecución con `↵` o cancelar con `esc`.

---

## 11. Estructura de paquetes

```
shellscheduler/
  cmd/shellscheduler/
    main.go           — entry point
  daemon/
    daemon.go         — loop principal, acepta conexiones
    proto.go          — Cmd, Evt, constantes de comandos y eventos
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
  tui/
    layout/
      layout.go       — Width, Truncate, PadRight, HRule, Box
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
