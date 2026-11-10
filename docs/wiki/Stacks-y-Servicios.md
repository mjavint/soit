# Stacks y servicios

SOIT distingue dos tipos de proyecto Compose:

- **infra**: `docker-compose.infra.yml` en la raíz. Contiene `db`, `nginx`,
  `certbot` y los servicios compartidos. Se identifica con el nombre `infra`.
- **stack**: un directorio `stacks/<name>/docker-compose.yml`. Contiene una
  instancia Odoo (servicio `odoo`, normalmente `db` no; usa la BD de infra) y
  sus volúmenes/addons.

El orden importa: `soit infra` gestiona la infraestructura; `soit stack`
gestiona solo stacks. Los stacks arrancan en el orden de `soit stack order`
(`stacks/.order`); si no hay archivo de orden, se usa orden alfabético. En
los alias agregados de raíz (`soit up`, `soit down`, ...), infra va primero
en `up/start` y al final en `down/stop` para no romper la red compartida
`<PROJECT_NAME>_shared`.

## Ciclo de vida

```bash
soit infra up
soit stack up
soit stack up odoo18
soit stack ps
soit stack health --wait --check
soit stack logs odoo18 --follow=false --tail 200
soit stack stop
soit stack start
soit stack restart --only odoo18
soit stack down
soit stack down odoo18
soit stack validate odoo18
soit stack remove odoo18
soit stack backup odoo18
soit stack order
```

| Comando | Efecto |
| --- | --- |
| `up` | Crea/arranca stacks y espera salud. Requiere infra salvo `--with-infra`. |
| `down` | Detiene y elimina contenedores/redes de stacks (no toca infra). |
| `start` | Arranca stacks detenidos. Requiere infra salvo `--with-infra`. |
| `stop` | Detiene stacks sin eliminarlos (no toca infra). |
| `restart` | `stop` + `start` de stacks. Requiere infra salvo `--with-infra`. |
| `ps` (alias `status`) | Estado y salud de los stacks. |
| `health` | Informe consolidado de stacks; `--check` devuelve exit 3. |
| `logs` | Logs de un stack o de todos los stacks. |
| `pull` | Descarga imágenes de stacks. |
| `build` | Construye imágenes con `build:`. |
| `update` | Pull + recrea solo stacks cuya imagen cambió. |
| `validate` | Valida compose files de stacks sin arrancar nada. |
| `remove` | Elimina un stack (down; volúmenes/archivos opcionales). |
| `order` | Ver o definir el orden de arranque por defecto. |
| `backup` | ZIP de archivos de stacks. |
| `exec` | Ejecuta un comando dentro de un contenedor. |
| `compose` | Pasa argumentos directamente a `docker compose` para un stack. |

## Flags de `stack up` / `down` / `start` / `stop` / `restart`

| Flag | Default | Uso |
| --- | --- | --- |
| `--only stringArray` | `[]` | Limita a stacks concretos; repetible. |
| `--wait` | `true` (`up`) | Espera a que los servicios estén healthy. |
| `--wait-timeout duration` | `3m` (`up`) | Espera máxima por proyecto. |
| `--continue-on-error` | `false` | Sigue con el resto si un stack falla. |
| `--with-infra` | `false` | Arranca/reinicia infra primero (`up`, `start`, `restart`). |
| `-V`, `--volumes` | `false` | **Destructivo** en `down`: elimina volúmenes. Requiere `--yes`. |

```bash
soit stack up odoo18
soit stack up --with-infra
soit stack up --only odoo18 --wait-timeout 10m
soit stack up --wait=false
soit stack up --continue-on-error
soit stack down odoo18
soit stack down --only odoo18
soit stack down --volumes --yes
```

> `soit stack down` y `soit stack stop` nunca tocan infra. Para bajar todo
> (incluida infra) usa `soit down`/`soit stop` (alias agregados) o primero
> `soit stack down` y luego `soit infra down`.

## Estado y salud

```bash
soit stack ps
soit stack ps -o json
soit stack list
soit stack health
soit stack health --wait --wait-timeout 5m
soit stack health --check
```

- `ps`: tabla `project|service|state|health|image`.
- `list`: stacks detectados con su base de datos (`db_name` de `odoo.conf`) y
  compose.
- `health`: resumen por proyecto; con `--check` sale con código 3 si algo no
  está sano.
- `--wait`: reintenta cada 5s hasta el timeout.

`health --check` es el comando recomendado para cron/CI:

```bash
soit --timeout 10m stack health --wait --check -q
```

## Logs

```bash
soit stack logs                       # todos los stacks, follow por defecto
soit stack logs odoo18 -f --tail 200
soit stack logs --since 24h
```

| Flag | Default | Uso |
| --- | --- | --- |
| `-f`, `--follow` | `true` | Seguir en vivo; `--follow=false` vuelca y sale. |
| `--tail int` | `100` | Líneas finales por servicio. |
| `--since string` | `""` | Timestamp o duración según `docker compose logs`. |

Con `-f` y varios proyectos, los logs se leen en paralelo. Sin `-f`, se
muestran secuencialmente para que la salida sea legible.

Los `odoo.conf` nuevos usan `logfile = /dev/stdout`, así que los logs de Odoo
aparecen aquí. Si un stack antiguo sigue escribiendo en
`/var/log/odoo/odoo.log`, ejecuta `instance create` para migrarlo.

Los `odoo.conf` nuevos también incluyen `http_interface = 0.0.0.0` para que
Odoo 20 en Docker acepte tráfico desde nginx.

## Ejecutar comandos dentro de un contenedor

```bash
soit stack exec <stack> <service> [flags] -- <command...>
```

| Flag | Default | Uso |
| --- | --- | --- |
| `--no-tty` | `false` | Sin pseudo-TTY; necesario en CI o sin terminal. |
| `-u`, `--user string` | `""` | Usuario dentro del contenedor. |
| `-w`, `--workdir string` | `""` | Directorio de trabajo. |
| `-e`, `--env stringArray` | `[]` | Variables `KEY=VALUE`; repetible. |

```bash
soit stack exec odoo18 odoo -- odoo shell -d odoo18
soit stack exec odoo18 odoo -- bash
soit stack exec odoo18 odoo --no-tty -- odoo --version
soit stack exec odoo18 odoo -u odoo -w /tmp -- env
soit stack exec odoo18 odoo -e LANG=es_ES.UTF-8 -- env
```

El `--` separa los flags de SOIT del comando interior. Sin `--`, Cobra puede
interpretar los flags del comando interno como propios.

## Actualizar imágenes

```bash
soit stack pull
soit stack build --only odoo18
soit stack update
soit stack update --only odoo18
soit stack update --force
soit --dry-run stack update
```

`update` compara los IDs de imagen antes y después de `pull` y recrea solo los
stacks cuya huella cambió. Si nada cambió, no recrea. `--force` fuerza la
recreación aunque la imagen sea la misma. Usa `soit infra update` para la
infraestructura.

## Escape hatch: `stack compose`

```bash
soit stack compose <stack> <docker compose args...>
```

Pasa todo tal cual a `docker compose -f <stack> ...`. Este comando
**desactiva el parseo de flags** de SOIT: lo que sigue al target es para
Docker. Para elegir la raíz, usa `--root` o `SOIT_ROOT` antes del comando.
Para la infraestructura usa `soit infra compose`.

```bash
soit stack compose odoo18 restart odoo
soit stack compose odoo18 config
soit --root /srv/odoo-infra stack compose odoo18 config
```

## Validar compose

```bash
soit stack validate
soit stack validate odoo18
soit stack validate --only odoo18 --only odoo17
soit stack validate -o json
```

Ejecuta `docker compose config --quiet` para los stacks seleccionados.
Es de solo lectura: valida sintaxis, interpolación y servicios sin crear ni
arrancar contenedores. Úsalo tras editar un compose y antes de `stack up`.
Usa `soit infra validate` para `docker-compose.infra.yml`.

## Eliminar un stack

```bash
soit stack remove odoo18
soit stack remove odoo18 --volumes --yes
soit stack remove odoo18 --files --yes
soit --dry-run stack remove odoo18 --files --yes
```

`remove` hace `down` **solo** de ese stack; no toca infra. Por defecto
conserva `stacks/<stack>/`, la BD, el vhost nginx y el certificado.

- `--volumes`: también elimina volúmenes nombrados. **Destructivo**, requiere
  `--yes`.
- `--files`: tras un `down` exitoso, borra `stacks/<stack>/` y lo quita de
  `stacks/.order`. **Destructivo**, requiere `--yes`.

Para una baja completa de instancia, además:

```bash
soit service remove odoo18.example.com
soit db drop odoo18 --terminate --yes
```

## Orden de arranque por defecto

Por defecto los stacks arrancan en orden alfabético. Para definir cuál debe
arrancar primero (y el resto), usa `stacks/.order`, un stack por línea:

```bash
soit stack order                          # ver el orden efectivo
soit stack order odoo20 odoo18 odoo17     # definir orden completo
soit stack order --first odoo20           # odoo20 primero, resto igual
soit stack order --reset                  # volver al orden alfabético
soit stack order --pretty                 # un stack por línea
soit stack order -o json                  # para scripts
```

`soit stack up`/`start`/`restart` respetan ese orden; `down`/`stop` lo
recorren al revés. Los stacks no listados se añaden al final en orden
alfabético. En los alias agregados de raíz, `infra` va primero en
`up`/`start` y al final en `down`/`stop`.

## Servicios nginx genéricos

`soit service` expone backends que no son Odoo (pgadmin, portainer, paneles,
APIs) detrás de nginx con TLS. El backend se usa **tal cual**: `host:port`,
sin prefijo `odoo-`.

### Listar

```bash
soit service list
soit service list -o json
```

Muestra `domain|backend|certificate|enabled|owner`; `owner=soit` si el sitio
lleva el marcador de SOIT, `owner=user` si es un archivo ajeno.

### Exponer

```bash
soit service expose <domain> --backend <host:port> [flags]
```

| Flag | Default | Uso |
| --- | --- | --- |
| `--backend string` | — (**requerido**) | Backend en la red compartida. |
| `--websocket string` | `""` | Backend WS para `/websocket` y `/longpolling`. |
| `--email string` | `ACME_EMAIL` | Email ACME. |
| `--cert-name string` | dominio | Nombre del certificado. |
| `--shared-cert string` | `""` | Reutiliza un certificado existente. |
| `--auth-basic` | `false` | Activa HTTP basic auth. |
| `--auth-user string` | `admin` | Usuario basic auth. |
| `--auth-password string` | `SOIT_AUTH_PASSWORD` o generado | Password basic auth. |
| `--skip-dns` | `false` | Omite verificación DNS. |
| `--allow-dns-mismatch` | `false` | Avisa si el DNS no coincide. |
| `--skip-challenge` | `false` | Omite la sonda HTTP-01. |

```bash
soit service expose pgadmin.example.com --backend pgadmin:80 --auth-basic
soit service expose portainer.example.com --backend portainer:9000
soit service expose odoo18.example.com \
  --backend odoo-odoo18:8069 --websocket odoo-odoo18:8072
soit service expose app.example.com --backend app:8000 --skip-dns --skip-challenge
```

Si se genera una contraseña de basic auth, se imprime **una sola vez**.
Guárdala o pásala explícitamente con `--auth-password` /
`SOIT_AUTH_PASSWORD`.

### Deshabilitar, habilitar y eliminar

```bash
soit service disable pgadmin.example.com   # mueve a conf.d/.disabled/
soit service enable pgadmin.example.com    # restaura
soit service remove pgadmin.example.com    # elimina el sitio
soit service list
```

`remove` no borra el certificado: queda en `certbot/conf/live/` para
reutilizarlo. Para una baja completa, elimina el certificado manualmente si
ya no lo necesitas.

## Propiedad de archivos

Los archivos generados por SOIT llevan:

```text
# managed-by: soit
```

- Si el archivo existe y es gestionado, SOIT lo converge y guarda backup.
- Si existe y no es gestionado, no lo toca salvo `--force`.
- Si no existe, lo crea.

Esto aplica a `docker-compose.yml`, `odoo.conf`, vhosts nginx, `.htpasswd` y
otros archivos gestionados.

## Troubleshooting de stacks

| Síntoma | Qué revisar |
| --- | --- |
| `db`/`nginx` no están corriendo | `soit infra up`; `soit infra ps`; `soit stack ps`. |
| Un servicio queda `starting` | `soit stack logs <stack> --follow=false`; `soit stack health --wait --wait-timeout 5m`. |
| `stack update` no recrea | La imagen no cambió; usa `--force` si quieres recrear igual. |
| `stack down --volumes` falla | Falta `--yes`; es destructivo. |
| `nginx -t` falla | SOIT restaura el archivo anterior; revisa `soit infra logs --follow=false`. |
| `service expose` falla por DNS | `dig +short <domain>`; `--skip-dns` solo para staging. |

Más casos: [Troubleshooting](Troubleshooting).
