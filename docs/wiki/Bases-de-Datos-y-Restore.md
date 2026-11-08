# Bases de datos y restore

SOIT opera PostgreSQL dentro del contenedor `db` de la infraestructura. No
necesitas `psql` en el host ni una `DATABASE_URL`: los comandos usan
`docker compose exec` y pasan credenciales por stdin, no por `argv`.

## Listar y crear

```bash
soit db list
soit db create <name>
```

`db create` usa `CREATE DATABASE ... TEMPLATE template0 ENCODING UTF8` y es
idempotente: si la base ya existe, no hace nada y avisa.

```bash
soit db list
soit db create demo_db
soit --dry-run db create demo_db
```

Los nombres deben ser identificadores PostgreSQL válidos: letras, dígitos y
guiones bajos, empezando por letra o dígito, máximo 63 caracteres. Las
mayúsculas se permiten en bases existentes y se citan siempre.

## Borrar

```bash
soit db drop <name> [--terminate] --yes
```

**⚠️ Destructivo.** Sin `--yes` falla como error de uso (código 2). Con
`--terminate` usa `DROP DATABASE ... WITH (FORCE)` para cortar conexiones
activas; sin él, una base en uso falla.

```bash
soit db drop demo_db --yes
soit db drop demo_db --terminate --yes
soit --dry-run db drop demo_db
```

`db drop` no borra el filestore, el stack, el vhost nginx ni el certificado.
Es solo la base de datos.

## Backup (BD + filestore)

```bash
soit db backup <db> --stack <stack>
```

Crea un ZIP estilo Odoo con `dump.sql` (o `dump.dump` con `--format custom`),
`filestore/<db>/` y `META-INF/soit.json`. Por defecto se guarda en
`<root>/dbs/<db>-<timestamp>.zip` (0600) con sidecar `.zip.sha256`.

```bash
soit db backup ydr_prod --stack ydrsoluciones
soit db backup demo --no-filestore
soit db backup demo --format custom --output dbs/demo.zip
```

Detalle completo: [Backups](Backups).

## Restaurar un backup Odoo

```bash
soit db restore <backup.zip> --db <database> [flags]
```

El ZIP debe contener:

```text
backup.zip
├── dump.sql | dump.dump | dump.backup | PGDMP
└── filestore/
    └── <database>/...
```

SOIT detecta el formato:

- `.sql`: SQL plano; se pasa a `psql`.
- `.dump`, `.backup`, `PGDMP`: formato custom; se pasa a `pg_restore`.
- Si hay varios, prefiere el custom.

El dump se extrae a `.soit/tmp/restore-*` con protección contra *zip-slip* y
se hace *streaming* a `psql`/`pg_restore` dentro del contenedor `db`. La
contraseña nunca se pasa por `argv`.

### Flujo recomendado

```bash
# 1. Crear la instancia SIN inicializar la BD
soit instance create demo.example.com \
  --odoo-version 17.0 --skip-init --skip-dns --skip-tls

# 2. Restaurar dump + filestore
soit db restore dbs/demo.zip --db demo --stack demo

# 3. Verificar
soit instance status demo
soit stack logs demo --follow=false --tail 200
```

Si el stack ya existe y la BD también, decide qué hacer con `--on-exists`.

### Flags

| Flag | Default | Uso |
| --- | --- | --- |
| `--db string` | — (**requerido**) | Base de datos destino. |
| `--stack string` | `ydrsoluciones` | Stack que usará la BD; define `odoo.conf` y filestore destino. **Pásalo siempre explícito**; el default es legacy. |
| `--odoo-version string` | inferida del compose | Solo para detectar `uid/gid` del filestore. |
| `--on-exists fail\|skip\|replace` | `fail` | Qué hacer si la BD existe. |
| `--filestore auto\|skip` | `auto` | Sincronizar filestore si el ZIP lo trae. |
| `--prune-filestore` | `false` | Borra archivos destino que no estén en el backup. |
| `--uid int` / `--gid int` | `0` (detectar) | Dueño del filestore. |
| `--no-chown` | `false` | No cambia la propiedad del filestore. |

### `--on-exists`

| Valor | Comportamiento |
| --- | --- |
| `fail` | Aborta si la BD existe (default seguro). |
| `skip` | No hace nada y termina con éxito. |
| `replace` | **Destructivo**: hace `DROP` y recrea. Requiere `--yes`. |

```bash
# Reponer una BD existente (destructivo)
soit db restore dbs/backup.zip --db ydr_prod --on-exists=replace --yes

# Si ya existe, no hacer nada
soit db restore dbs/backup.zip --db ydr_prod --on-exists=skip
```

### Filestore y ownership

Si el ZIP trae `filestore/`, SOIT lo sincroniza archivo por archivo hacia:

```text
stacks/<stack>/data/filestore/<database>/
```

- `--prune-filestore` elimina archivos destino que no estén en el backup.
  **Peligroso** si el backup es parcial.
- El UID/GID se detecta de la imagen Odoo (`odoo:<version>` → `id -u odoo`,
  fallback `101:101`). La versión se toma de `--odoo-version` o del `image:`
  del compose del stack.
- Si no eres root, SOIT avisa y muestra el `chown` exacto que debes ejecutar.
- `--no-chown` deja la propiedad como está; útil si el host ya tiene el
  UID/GID correcto o no tienes permisos.

```bash
soit db restore dbs/backup.zip --db demo --stack demo --no-chown
soit db restore dbs/backup.zip --db demo --stack demo --uid 101 --gid 101
soit db restore dbs/backup.zip --db demo --stack demo --filestore=skip
```

### Verificación y logs

Después del dump, SOIT cuenta las tablas de la BD. Si hay menos de 10,
considera el restore fallido y muestra las últimas líneas del log:

```text
restore failed: demo has only 3 tables
last log lines:
...
```

El log completo queda en:

```text
.soit/logs/restore-*.log
```

Además, SOIT converge `db_name` en `stacks/<stack>/odoo.conf`, reinicia Odoo
solo si el archivo cambió y verifica `http://odoo-<stack>:8069/web/health`.

### Ejemplos

```bash
# Flujo estándar
soit db restore dbs/odoo17_ydr_prod.zip --db ydr_prod --stack ydrsoluciones

# Reemplazar una BD existente
soit db restore dbs/backup.zip --db ydr_prod --on-exists=replace --yes

# Solo dump, sin filestore ni chown (CI/staging)
soit db restore dbs/backup.zip --db test --filestore=skip --no-chown

# Forzar versión para ownership cuando el stack aún no tiene compose
soit db restore dbs/backup.zip --db ydr_prod --stack ydrsoluciones --odoo-version 17.0

# Plan sin mutar
soit --dry-run db restore dbs/backup.zip --db demo --stack demo
```

## Backups

SOIT **no crea backups**. La restauración está soportada, pero la copia de
seguridad es responsabilidad de tu proceso externo (por ejemplo, el backup
de Odoo, `pg_dump` o una herramienta de volúmenes). Guarda los ZIP en
`dbs/` o en el almacenamiento que uses y verifica que incluyan dump y
filestore.

Un backup completo debe permitir:

1. Recrear la BD desde el dump.
2. Restaurar el filestore con la misma ruta `<database>/`.
3. Volver a apuntar `db_name` al nombre correcto.
4. Arrancar Odoo y responder en `/web/health`.

## Troubleshooting

| Síntoma | Qué revisar |
| --- | --- |
| `db` no está corriendo | `soit infra up`; `soit infra ps`. |
| `password authentication failed` | `soit config show`; revisa `POSTGRES_USER`/`POSTGRES_PASSWORD`. |
| `database ... already exists` | Usa `--on-exists=skip` o `--on-exists=replace --yes`. |
| `only N tables` | El dump está incompleto o falló; revisa `.soit/logs/restore-*.log`. |
| Filestore con dueño incorrecto | Revisa `--uid/--gid`, `--no-chown` y el `chown` sugerido. |
| Odoo no healthy tras restore | `soit stack logs <stack> --follow=false --tail 200`; revisa `odoo.conf`. |
| `--stack` incorrecto | El default es `ydrsoluciones`; pasa el stack real. |
| ZIP sin filestore | Se restaura solo la BD; aviso en la salida. |

Más casos: [Troubleshooting](Troubleshooting).
