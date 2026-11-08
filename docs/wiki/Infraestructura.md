# Infraestructura

La infraestructura es el proyecto Compose compartido que SOIT gestiona con
`soit infra *`. Contiene los servicios de red y datos que todos los stacks
usan: PostgreSQL, nginx y certbot. Los stacks Odoo viven en `stacks/<name>/`
y se gestionan con `soit stack *`.

## Responsabilidades

| Área | Comando | Qué toca |
| --- | --- | --- |
| Infraestructura | `soit infra *` | `docker-compose.infra.yml`, `.env`, nginx base, certbot, red compartida |
| Stacks | `soit stack *` | `stacks/<name>/docker-compose.yml`, contenedores Odoo, filestore |
| Instancias | `soit instance *` | caso de uso alto nivel: stack + DB + TLS + nginx |
| Base de datos | `soit db *` | PostgreSQL, dumps y restores |
| Común | `soit doctor`, `soit config`, `soit backup`, `soit version` | diagnósticos, configuración y backups |

`soit stack up|start|restart` **no** toca la infraestructura por defecto;
exigen que `db` y `nginx` estén corriendo o que pases `--with-infra`. Los
alias ocultos de raíz (`soit up`, `soit down`, `soit ps`, ...) conservan el
comportamiento agregado anterior: infra primero en `up/start/restart` e
infra al final en `down/stop`.

## Crear una infraestructura nueva

```bash
soit infra init ./odoo-infra
cd ./odoo-infra
soit infra up
soit instance create odoo18.example.com --odoo-version 18.0
```

`soit infra init [dir]` no necesita Docker ni una raíz existente. Crea la
estructura mínima:

```text
<root>/
├── docker-compose.infra.yml
├── .env                     # 0600, secretos generados
├── .env.example
├── .gitignore
├── nginx/conf.d/.disabled/
├── certbot/conf/
├── certbot/www/.well-known/acme-challenge/
├── stacks/.order
├── dbs/
└── .soit/{backups,logs,secrets,tmp}/
```

Por defecto incluye `db`, `nginx` y `certbot`. Con `--with-pgadmin` también
incluye `pgadmin` limitado a `127.0.0.1:5050`.

Flags principales:

| Flag | Default | Uso |
| --- | --- | --- |
| `--project-name` | `odoo-infra` | prefijo del proyecto Compose |
| `--postgres-user` | `odoo` | usuario PostgreSQL |
| `--postgres-password` | generado | contraseña PostgreSQL |
| `--pg-version` | `16` | versión de PostgreSQL |
| `--acme-email` | — | email para Let's Encrypt |
| `--with-pgadmin` | `false` | incluye pgAdmin en localhost |
| `--force` | `false` | sobrescribe archivos no gestionados tras hacer backup |

Un `.env` existente nunca se sobrescribe: los secretos no se rotan al
re-ejecutar `init`. Los archivos gestionados llevan el marcador
`# managed-by: soit`; un archivo distinto sin marcador se deja intacto
salvo `--force`.

## Ciclo de vida

```bash
soit infra up                 # db, nginx, certbot
soit infra ps
soit infra health --check
soit infra logs --follow=false --tail 200
soit infra restart
soit infra stop
soit infra start
soit infra down
```

`infra down` y `infra stop` se niegan mientras haya stacks corriendo,
porque la red compartida y la base de datos desaparecerían debajo de ellos.
Primero baja los stacks (`soit stack down`) o usa `--force`.

## Validar y escape hatch

```bash
soit infra validate
soit infra compose ps
soit infra compose config
```

`infra validate` ejecuta `docker compose config --quiet` sin arrancar
contenedores. `infra compose` pasa argumentos directamente a Docker Compose
(ver `soit infra compose --help`).

## Actualizar imágenes

```bash
soit infra pull
soit infra update
soit infra update --force
soit infra build
```

`update` compara el fingerprint de imágenes antes y después del pull; si no
cambió, deja la infraestructura corriendo. Con `--force` recrea igualmente.

## Backup de archivos

```bash
soit infra backup
soit infra backup --no-secrets
soit infra backup --output-dir /backups/soit
```

Ver [Backups](Backups) para el formato ZIP, el manifiesto y el checksum.
