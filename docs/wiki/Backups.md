# Backups

SOIT distingue dos tipos de salva:

- **Base de datos + filestore** (`soit db backup`): ZIP estilo Odoo,
  restaurable con `soit db restore`.
- **Archivos de infraestructura y stacks** (`soit infra backup`,
  `soit stack backup`, `soit backup`): ZIP de configuración, sin dumps ni
  filestore por defecto.

Todos los ZIP se escriben con modo `0600`, incluyen `META-INF/soit.json` y
generan un sidecar `.zip.sha256`.

## Base de datos + filestore

```bash
soit db backup odoo18c --stack odoo18c
soit db backup ydr_prod --stack ydrsoluciones
soit db backup staging --no-filestore
soit db backup staging --format custom --output dbs/staging.zip
soit --dry-run db backup staging --stack demo
```

| Flag | Default | Uso |
| --- | --- | --- |
| `--stack` | inferido de `odoo.conf` | stack dueño del filestore |
| `--output` | `<root>/dbs/<db>-<timestamp>.zip` | ruta exacta del ZIP |
| `--format` | `odoo` | `odoo` = `dump.sql`; `custom` = `dump.dump` (`-Fc`) |
| `--no-filestore` | `false` | solo base de datos |

Contenido:

```text
dump.sql                    # o dump.dump con --format custom
filestore/<db>/...          # filestore del stack
META-INF/soit.json          # database, stack, formato, creado, archivos
```

El dump se ejecuta con `pg_dump` dentro del contenedor `db` y se transmite
por stdout: la contraseña nunca aparece en `argv`. Si el filestore no existe,
SOIT avisa y continúa solo con la base de datos.

Restauración:

```bash
soit db restore dbs/odoo18c-20261107T120000.zip --db odoo18c --stack odoo18c
```

## Infraestructura

```bash
soit infra backup
soit infra backup --no-secrets
soit infra backup --output-dir /backups/soit
```

Incluye `docker-compose.infra.yml`, nginx, certbot, `certbot/www` y
`stacks/.order`. Por defecto también incluye `.env` y las claves de certbot:
mantén el ZIP privado o usa `--no-secrets` para compartirlo.

## Stacks

```bash
soit stack backup
soit stack backup odoo18c
soit stack backup --only odoo18c --only odoo17c
soit stack backup odoo18c --include-data
```

Incluye `docker-compose.yml`, `odoo.conf` y `addons/` de cada stack. No
incluye la base de datos ni el filestore; para eso usa `soit db backup`.
Con `--include-data` también incluye `data/` completo (puede ser grande).

## Todo (configuración)

```bash
soit backup
soit backup --no-secrets
soit backup --output-dir /backups/soit
```

`soit backup` crea un solo ZIP con la infraestructura y todos los stacks
(solo configuración). Es la salva más simple para versionar la
infraestructura, pero no sustituye a `soit db backup`.

## Verificar un ZIP

```bash
zipinfo mi-backup.zip
unzip -p mi-backup.zip META-INF/soit.json
sha256sum -c mi-backup.zip.sha256
```

La restauración de archivos de infraestructura/stacks no está automatizada:
descomprime el ZIP en un árbol nuevo y revisa los diffs antes de arrancar.
