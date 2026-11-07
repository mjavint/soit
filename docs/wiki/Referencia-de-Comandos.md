# Referencia de comandos

Esta página es un mapa del árbol de comandos. La sintaxis exacta y los flags
de la versión instalada siempre están en:

```bash
soit --help
soit <comando> --help
soit help <comando>
```

La referencia exhaustiva con defaults y ejemplos está en
[`USAGE.md`](https://github.com/mjavint/soit/blob/main/USAGE.md). Aquí se
resume qué hace cada comando y cuándo usarlo.

## Grupos del comando raíz

| Grupo | Comandos | Para qué |
| --- | --- | --- |
| `start` | `doctor`, `config` | Diagnóstico y configuración inicial. |
| `infra` | `stack` | Infraestructura Docker y stacks Odoo. |
| `instances` | `instance`, `service` | Instancias Odoo y sitios nginx genéricos. |
| `data` | `cert`, `db` | Certificados y PostgreSQL. |
| `meta` | `version`, `completion`, `help` | Versión, autocompletado y ayuda. |

## Diagnóstico y configuración

| Comando | Qué hace | Flags principales |
| --- | --- | --- |
| `soit doctor` | Diagnóstico de solo lectura: Docker, Compose, raíz, `.env`, red, servicios, certificados, timer, imágenes `:latest`, secretos. | `--strict` |
| `soit config show` | Configuración efectiva con secretos redactados. | `-o json` |
| `soit config validate` | Valida requeridos y rutas de la infraestructura. | — |

```bash
soit doctor --strict
soit doctor -o json
soit config show
soit --env-file .env.staging config show
```

## Stacks

Alias del grupo: `stacks`.

| Comando | Qué hace |
| --- | --- |
| `soit stack up [stack]` | Levanta infra y todos los stacks, con espera de salud. |
| `soit stack down [stack]` | Baja stacks en orden inverso y luego infra. |
| `soit stack start` / `stop` / `restart [stack]` | Arranca, detiene o reinicia contenedores sin eliminarlos. |
| `soit stack ps` (alias `status`) | Estado y salud de todos los servicios. |
| `soit stack list` (alias `ls`) | Stacks detectados, base de datos y compose. |
| `soit stack health` | Informe de salud; `--check` devuelve exit 3. |
| `soit stack logs [stack\|infra]` | Logs de infra o de un stack. |
| `soit stack pull` / `build` / `update` | Actualiza imágenes, construye o recrea solo lo que cambió. |
| `soit stack validate [stack]` | Valida compose files sin arrancar nada. |
| `soit stack remove <stack>` | Elimina un stack (down; volúmenes/archivos opcionales). |
| `soit stack order [stack...]` | Ver o definir el orden de arranque por defecto (`stacks/.order`). |
| `soit stack exec <stack> <svc> -- <cmd>` | Ejecuta un comando dentro de un contenedor. |
| `soit stack compose <infra\|stack> <args>` | Pasa argumentos directamente a `docker compose`. |

Flags más usados:

```bash
soit stack up odoo18
soit stack up --only odoo18 --wait-timeout 5m
soit stack down odoo18
soit stack down --volumes --yes
soit stack validate odoo18
soit stack remove odoo18
soit stack order --first odoo20
soit stack health --wait --check
soit stack logs odoo18 --follow=false --tail 200 --since 1h
soit stack exec odoo18 odoo --no-tty -- odoo shell -d odoo18
soit stack compose infra ps
```

Detalle: [Stacks y servicios](Stacks-y-Servicios).

## Instancias Odoo

Alias del grupo: `instances`.

| Comando | Qué hace |
| --- | --- |
| `soit instance create <domain> --odoo-version <ver>` | Crea o converge DNS, stack, BD, TLS, inicialización y salud. |
| `soit instance status [stack]` | Estado de una instancia o de todas. |
| `soit instance list` (alias `ls`) | Lista resumida de stacks Odoo. |

Alias de subcomandos: `instance new` = `create`; `instance show` = `status`;
`instance ls` = `list`.

```bash
soit instance create odoo18.example.com --odoo-version 18.0
soit instance create staging.example.com --odoo-version 18.0 --skip-dns --skip-tls
soit instance status
soit instance status odoo18
soit instance list -o json
```

Detalle: [Instancias Odoo](Instancias-Odoo).

## Certificados

Alias del grupo: `certs`, `certificate`, `certificates`.

| Comando | Qué hace |
| --- | --- |
| `soit cert list` (alias `ls`) | Lista certificados, dominios, días y emisor. |
| `soit cert status` | Igual que `list`; `--check` devuelve exit 3 si vence en ≤30 días. |
| `soit cert issue <domain>` | Emite un certificado si falta o no cubre el dominio. |
| `soit cert renew [domain]` | Renueva los certificados que toquen. |
| `soit cert reload` | Recarga nginx ahora. |
| `soit cert reload-if-changed` | Recarga solo si hubo renovación real. |
| `soit cert install-timer` | Instala `/etc/cron.d/soit-cert-reload`. |
| `soit cert uninstall-timer` | Quita el timer. |

```bash
soit cert list
soit cert status --check
soit cert issue odoo18.example.com --bootstrap
soit cert renew --simulate
sudo soit cert install-timer --every-minutes 15
soit cert install-timer --print-cron
```

Detalle: [TLS y certificados](TLS-y-Certificados).

## Servicios nginx

Alias del grupo: `services`.

| Comando | Qué hace |
| --- | --- |
| `soit service list` (alias `ls`) | Lista sitios nginx, incluidos los deshabilitados. |
| `soit service expose <domain>` (alias `add`) | Expone un backend `host:port` con TLS. |
| `soit service disable <domain>` | Mueve el sitio a `conf.d/.disabled/`. |
| `soit service enable <domain>` | Restaura el sitio desde `.disabled/`. |
| `soit service remove <domain>` | Elimina el sitio; conserva el certificado. |

```bash
soit service expose pgadmin.example.com --backend pgadmin:80 --auth-basic
soit service expose app.example.com --backend app:8000 --skip-dns --skip-challenge
soit service disable pgadmin.example.com
soit service enable pgadmin.example.com
soit service remove pgadmin.example.com
```

Detalle: [Stacks y servicios](Stacks-y-Servicios).

## Bases de datos

Alias del grupo: `database`, `databases`.

| Comando | Qué hace |
| --- | --- |
| `soit db list` (alias `ls`) | Lista bases de datos no-template. |
| `soit db create <name>` | Crea la BD si no existe. |
| `soit db drop <name>` | **Destructivo**; requiere `--yes`. |
| `soit db restore <backup.zip>` | Restaura dump + filestore y converge el stack. |

```bash
soit db list
soit db create demo_db
soit db drop demo_db --terminate --yes
soit db restore dbs/backup.zip --db ydr_prod --stack ydrsoluciones
soit db restore dbs/backup.zip --db ydr_prod --on-exists=replace --yes
```

Detalle: [Bases de datos y restore](Bases-de-Datos-y-Restore).

## Miscelánea

| Comando | Qué hace |
| --- | --- |
| `soit version` | Versión, commit, fecha, Go y plataforma. |
| `soit completion <shell>` | Genera autocompletado para bash, zsh, fish o powershell. |
| `soit help [command]` | Ayuda de Cobra. |
| `soit --version` | Atajo de versión en el root. |

## Alias de la raíz

Estos alias existen por comodidad y por compatibilidad con los scripts
legacy. Son comandos ocultos en `--help`:

| Alias | Equivalente |
| --- | --- |
| `soit up` / `down` / `start` / `stop` / `restart` | `soit stack <mismo>` |
| `soit ps` / `status` | `soit stack ps` |
| `soit health` / `logs` / `pull` / `update` / `build` | `soit stack <mismo>` |
| `soit list` / `ls` / `exec` | `soit stack <mismo>` |
| `soit certs` | `soit cert list` |

## Flags globales

Disponibles en todos los comandos: `--root`, `--env-file`, `--public-ip`,
`--dry-run`, `--yes`, `--force`, `--no-color`, `--verbose`, `--quiet`,
`--log-format`, `--output`, `--timeout` y `--lock-timeout`.

Detalle y precedencia: [Configuración](Configuracion).

## Códigos de salida

| Código | Significado |
| --- | --- |
| `0` | Éxito, incluido “nada que hacer”. |
| `1` | Error de ejecución. |
| `2` | Error de uso. |
| `3` | Deriva detectada (`--check` o `doctor --strict`). |

## Chuleta

```bash
# Infra
soit doctor
soit stack up
soit stack ps
soit stack health --wait --check

# Instancia
soit instance create odoo18.example.com --odoo-version 18.0
soit instance status odoo18

# Logs y shell
soit stack logs odoo18 --follow=false --tail 200
soit stack exec odoo18 odoo -- odoo shell -d odoo18

# Datos
soit db list
soit db restore dbs/backup.zip --db odoo18 --stack odoo18

# TLS
soit cert status --check
sudo soit cert install-timer
```
