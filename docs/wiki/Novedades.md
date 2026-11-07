# Novedades

Esta página resume los cambios de comportamiento y ergonomía más recientes.
No sustituye al changelog de GitHub Releases; sirve para entender qué cambió
en la operación diaria.

## Diagnóstico de instancias

- `instance create` ejecuta la inicialización de Odoo con
  `--logfile=/dev/stderr`, de modo que la excepción real se captura y se
  resume en el error.
- El aviso `Can't find .pfb for face 'Courier'` se trata como benigno
  (ReportLab) y no se elige como causa del fallo.
- Los errores de inicialización incluyen hints con:
  - `soit stack logs <stack> --follow=false --tail 200`,
  - reintento manual con `--logfile=/dev/stderr`,
  - flujo `--skip-init` + `soit db restore`.
- Si se detecta un fallo de conexión/autenticación a PostgreSQL, se añaden
  hints para revisar `soit stack ps` y `soit config show`.
- Si se detecta el `logfile` legacy, se sugiere re-ejecutar `instance create`
  para migrarlo.
- Si Odoo falla con `PermissionError` en `/var/lib/odoo/filestore`, hay un hint
  para `sudo chown -R 101:101 <root>/stacks/<stack>/data`. Además,
  `instance create` crea `data/filestore`, `data/sessions` y `data/addons` y,
  como root, ajusta el dueño de `data/` al UID/GID de la imagen Odoo.

## Logs de Odoo

- Los `odoo.conf` nuevos usan `logfile = /dev/stdout`.
- Los stacks gestionados antiguos migran de `/var/log/odoo/odoo.log` a
  `/dev/stdout` en el siguiente `instance create`.
- Los logs se ven con `soit stack logs <stack>`.

## Salida y errores

- `compose.RunCapture` transmite stdout y stderr del contenedor a stderr en
  vivo, serializados con un `lockedWriter`. Así `-o json` sigue limpio en
  stdout.
- `runner.SummarizeOutput` elige la última línea significativa, ignora ruido y
  filtra el warning de Courier.
- `ui.WithHints` permite adjuntar pistas a cualquier error; `main` las imprime
  después del error en stderr.
- Los errores de uso (código 2) se detectan antes de tocar el sistema.

## Stacks

- `soit stack up|down|start|stop|restart` aceptan un stack posicional
  (`soit stack up odoo18`) además de `--only`.
- `soit stack validate [stack]` valida compose files con
  `docker compose config --quiet`, sin arrancar contenedores.
- `soit stack remove <stack>` baja un stack; `--volumes` y `--files` permiten
  borrar volúmenes y `stacks/<stack>/` con `--yes`.
- `soit stack order` define el orden de arranque por defecto en
  `stacks/.order` (`--first`, orden completo, `--reset`, `--pretty`).

## Ayuda y ergonomía

- El comando raíz agrupa comandos (`start`, `infra`, `instances`, `data`,
  `meta`).
- `Long` y `Example` incluyen contexto y ejemplos por comando.
- Alias visibles: `instance new`, `instance show`, `instance ls`, `stack ls`,
  `cert ls`, `service ls`, `service add`, `db ls`.
- Alias de grupo: `stacks`, `instances`, `services`, `certs`,
  `certificate`, `certificates`, `database`, `databases`.
- Validación fail-fast de argumentos:
  - `instance create` exige un dominio y `--odoo-version`,
  - `db restore` exige un ZIP y `--db`,
  - `service expose` exige un dominio y `--backend`.
- Los errores de flags incluyen `run '<cmd> --help' to see valid flags and
  examples`.
- `instance create` acepta `--wait-timeout` (default `3m`).

## Releases y CI

- Se eliminó Windows de GoReleaser y de la matriz de CI.
- Plataformas publicadas: Linux/macOS × amd64/arm64.
- Se corrigió la configuración de GoReleaser v2 (sin `format_overrides` v1).
- La CI valida `go build`, `go vet` y `go test -race` en Ubuntu y macOS, más
  `govulncheck`.

## Documentación

- `README.md` y `USAGE.md` se actualizaron con `--wait-timeout`, alias,
  comportamiento de `logfile` y hints.
- Esta wiki añade flujos operativos, troubleshooting, arquitectura y runbook.

## Compatibilidad

- El contrato de idempotencia no cambió: inspeccionar, planear, aplicar solo
  diferencias.
- Los archivos no gestionados siguen protegidos; `--force` sigue siendo
  explícito.
- El default legacy de `db restore --stack` sigue siendo `ydrsoluciones` por
  compatibilidad; se recomienda pasar `--stack` explícito.

## Pendiente de release

Estos cambios están en la rama de desarrollo y se publicarán en el próximo
tag. Hasta entonces, `soit <comando> --help` del binario instalado es la
fuente de verdad.
