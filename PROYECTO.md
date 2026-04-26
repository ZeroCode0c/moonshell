# ShellScheduler — Documento de Proyecto

## Visión

TUI en Go para ejecutar y encadenar comandos de shell con **visibilidad real de progreso**, velocidad y ETA. Las tareas forman un DAG de dependencias y se ejecutan en segundo plano mediante un daemon, de modo que la TUI puede cerrarse y reabrirse sin interrumpir nada.

---

## Estado Actual

### Implementado

| Feature | Estado |
|---------|--------|
| Cola de tareas con pool de workers ajustable en runtime | ✅ |
| DAG de dependencias (BLOCKED → QUEUED automático) | ✅ |
| Estados completos: DRAFT → BLOCKED/QUEUED → RUNNING → DONE/FAILED | ✅ |
| Pausa / Resume (SIGSTOP / SIGCONT al process group) | ✅ |
| Cancelar tarea (mantiene la tarea en la lista) | ✅ |
| Reset de tarea a DRAFT (desde cualquier estado terminal o QUEUED/BLOCKED) | ✅ |
| Reordenar cola (K / J) | ✅ |
| Duplicar tarea | ✅ |
| Daemon con Unix socket + persistencia JSON | ✅ |
| Progreso vía `/proc/<pid>/io` (`rchar` / `wchar`) | ✅ |
| Integración con herramienta `progress` para coreutils | ✅ |
| Auto-detección del archivo de entrada para calcular el total | ✅ |
| Fallback a bytes transferidos cuando no hay total (pipelines) | ✅ |
| Velocidad y ETA en tiempo real | ✅ |
| Panel de log en split-view (stdout / stderr con colores) | ✅ |
| Copiar log al portapapeles (`wl-copy`) | ✅ |
| WorkDir por tarea con valor por defecto al CWD | ✅ |
| Editor de dependencias con detección de ciclos | ✅ |
| Modal de edición unificado (comando / workdir / deps) | ✅ |
| Confirmación de eliminación (alerta si hay dependientes) | ✅ |
| Validación pre-commit (sintaxis, ejecutable, paths, env, conflictos) | ✅ |
| Vista overlay DAG | ✅ |
| Menú contextual unificado (`?`) | ✅ |
| Captura de stderr completo en tarea fallida | ✅ |
| Historial de log en disco por tarea | ✅ |
| Templates: guardar, cargar, renombrar, editar comando, eliminar | ✅ |

### Estrategias de progreso disponibles

| Estrategia | Cuándo se usa |
|-----------|---------------|
| `ProgressCmd` | Comandos coreutils conocidos cuando `progress` está en PATH |
| `ProcIORead(total)` | Fallback general; total auto-detectado del archivo de input más grande |
| `ProcIOWrite(total)` | Configurable por tarea |
| `FileGrowth(path, total)` | Configurable por tarea |
| `StdoutRegex(pattern, group)` | Configurable por tarea |
| `None` | Spinner puro |

Para pipelines sin archivos regulares (p.ej. `dd if=/dev/zero | dd of=/dev/null`), el sistema muestra bytes transferidos en tiempo real sin porcentaje.

---

## Arquitectura

```
shellscheduler/
  cmd/shellscheduler/
    main.go           — entry point: arranca TUI o daemon
  daemon/
    daemon.go         — loop principal, acepta conexiones del socket
    proto.go          — tipos Cmd / Evt y constantes del protocolo
  scheduler/
    scheduler.go      — pool + scheduling; AddTask, Commit, Pause, Cancel, Templates…
    dag.go            — resolución de dependencias, propagación de estado
  exec/
    exec.go           — runner shell, process group, fan-out I/O, observer 500ms
  progress/
    strategy.go       — interface Strategy
    procio.go         — ProcIORead, ProcIOWrite, FileGrowth, FileSize
    cmd.go            — ProgressCmd (herramienta `progress`), childPIDs
    regex.go          — StdoutRegex
    composite.go      — Composite
  store/
    model.go          — tipos Task, Template, Status, ProgressCfg, State
    store.go          — load / save state.json
  tasklog/
    writer.go         — LogWriter: archivo en disco + callbacks por línea
    ring.go           — RingBuffer (últimas N líneas para la TUI)
  tui/
    layout/
      layout.go       — Truncate, PadRight, HRule, Box, Width
    model.go          — Bubbletea model, todos los modos de interacción
    view.go           — render: tabla, barras, modales, split-view log (tema Eldritch)
    keys.go           — keybindings
    commands.go       — UICmd, normalCmds() — fuente única de verdad para todas las acciones
    validate.go       — validaciones pre-commit
    dagview.go        — overlay del grafo DAG
    client.go         — cliente del Unix socket
```

---

## Teclado

| Tecla | Acción |
|-------|--------|
| `↑` / `k` | Cursor arriba |
| `↓` / `j` | Cursor abajo |
| `K` / `J` | Reordenar tarea arriba / abajo en la cola |
| `a` | Añadir tarea nueva (DRAFT) |
| `r` | Commit tarea seleccionada (DRAFT → QUEUED / BLOCKED) |
| `R` | Commit todas las DRAFTs |
| `b` | Reset a DRAFT (desde estado terminal, QUEUED o BLOCKED) |
| `x` | Cancelar tarea activa (mantiene la tarea en la lista) |
| `p` | Pausa / Resume |
| `m` | Modal de edición → `e` comando, `w` workdir, `A` dependencias |
| `w` | Editar workdir directamente |
| `A` | Abrir editor de dependencias de la tarea seleccionada |
| `y` | Duplicar tarea seleccionada (crea copia en DRAFT) |
| `d` | Eliminar tarea (pide confirmación; alerta roja si tiene dependientes) |
| `T` | Guardar tarea actual como template |
| `t` | Usar template (picker con tabla nombre + comando) |
| `P` | Cambiar tamaño del pool (ESC o Enter guardan) |
| `l` | Toggle panel de log (split-view) |
| `c` | Copiar log al portapapeles (`wl-copy`) |
| `e` | Ver mensaje de error completo de la tarea fallida |
| `g` | Vista overlay del DAG |
| `?` | Menú contextual unificado |
| `q` | Salir TUI (daemon sigue corriendo) |
| `Q` | Salir TUI y detener daemon (cancela todo) |

---

## Protocolo TUI ↔ Daemon

**Comandos (TUI → Daemon):**

| Comando | Campos adicionales |
|---------|-------------------|
| `Subscribe` | — |
| `GetState` | — |
| `AddTask` | `task` |
| `CommitTask` | `id` |
| `CommitAll` | — |
| `PauseTask` | `id` |
| `ResumeTask` | `id` |
| `CancelTask` | `id` |
| `ResetTask` | `id` |
| `RemoveTask` | `id` |
| `MoveUp` | `id` |
| `MoveDown` | `id` |
| `SetPool` | `size` |
| `SetDeps` | `id`, `deps` |
| `SetWorkDir` | `id`, `work_dir` |
| `SetCommand` | `id`, `command` |
| `AddTemplate` | `template` |
| `UpdateTemplate` | `template` |
| `RemoveTemplate` | `id` |
| `Shutdown` | — |

**Eventos (Daemon → TUI):** `StateSnapshot` (incluye tareas + templates + pool size), `TaskUpdate`, `LogLine`

---

## Decisiones de diseño

- **Progreso vía `/proc/io`**: funciona con cualquier binario sin modificarlo; solo Linux. Se usa `rchar`/`wchar` (syscalls totales) en lugar de `read_bytes`/`write_bytes` (solo disco) para capturar correctamente archivos cacheados en memoria.
- **Herramienta `progress` del sistema**: para comandos coreutils conocidos (`cp`, `mv`, `dd`, `tar`, `rsync`, `gzip`…) se delega al binario `progress` que lee los file descriptors abiertos y proporciona porcentaje exacto. Para pipelines, se sondean también los procesos hijo mediante `/proc/<pid>/task/<pid>/children`.
- **SIGSTOP/SIGCONT al process group**: pausa y reanuda todos los procesos del pipeline a la vez, no solo el proceso raíz.
- **DAG con DRAFT**: las tareas pueden definirse y enlazarse antes de comprometerse, permitiendo diseñar un pipeline completo y lanzarlo todo de golpe con `R`.
- **Validación pre-commit**: en lugar de rechazar comandos incorrectos silenciosamente, el sistema muestra un modal de advertencia con categorías (sintaxis, ejecutable, paths, variables de entorno, conflictos de salida entre tareas) y deja al usuario decidir si continuar.
- **`normalCmds()` como fuente única**: todas las acciones de modo normal están definidas en `commands.go`. Tanto el handler directo de teclado como el menú `?` consumen la misma lista, garantizando que siempre estén sincronizados.
- **Tema Eldritch dark**: colores hex en lipgloss; cursor naranja `#ff9e64`, acento púrpura `#a48cf4`, errores rojo-rosa `#f7768e`, running verde `#9ece6a`.

---

## Pendiente / Ideas futuras

- Soporte de timeout y retry por tarea (campos en el modelo, lógica en el scheduler)
- Estrategia `StderrRegex` para herramientas que emiten progreso por stderr (wget, curl)
- Limpieza automática de logs antiguos
- Comando `shellscheduler history` para ver tareas completadas
