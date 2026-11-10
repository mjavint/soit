# Migración y alias

SOIT reemplaza los scripts shell legacy sin cambiar los archivos originales.
Esta página resume el mapa de migración, los alias de compatibilidad y los
cambios de comportamiento que afectan a una infraestructura existente.

## Scripts legacy → SOIT

| Legacy | SOIT |
| --- | --- |
| `./manage.sh up` | `soit up` (o `soit infra` + `soit stack`) |
| `./manage.sh down` | `soit down` |
| `./manage.sh start` | `soit start` |
| `./manage.sh stop` | `soit stop` |
| `./manage.sh restart` | `soit restart` |
| `./manage.sh ps` / `status` | `soit ps` (o `soit infra ps` + `soit stack ps`) |
| `./manage.sh health` | `soit health` (o `soit infra/stack health`) |
| `./manage.sh logs [stack]` | `soit logs [stack\|infra]` (o `soit stack/infra logs`) |
| `./manage.sh pull` | `soit pull` (o `soit infra/stack pull`) |
| `./manage.sh update` | `soit update` (o `soit infra/stack update`) |
| `./manage.sh build` | `soit build` (o `soit infra/stack build`) |
| `./manage.sh list` / `ls` | `soit stack list` / `soit instance list` |
| `./manage.sh exec <stack> <svc> <cmd...>` | `soit stack exec <stack> <svc> -- <cmd...>` |
| `./manage.sh infra <args...>` | `soit infra compose <args...>` |
| `./manage.sh stack <name> <args...>` | `soit stack compose <name> <args...>` |
| `./odoo-instance.sh <domain> --odoo-version <ver>` | `soit instance create <domain> --odoo-version <ver>` |
| `./odoo-instance.sh renew [domain] --force` | `soit cert renew [domain]` |
| `./odoo-instance.sh renew --dry-run` | `soit cert renew --simulate` |
| `./odoo-instance.sh certs` | `soit cert list` / `soit cert status` |
| `./restore.sh <zip> <db> [stack]` | `soit db restore <zip> --db <db> --stack <stack>` |
| `./add-service-ssl.sh <domain> <host:port>` | `soit service expose <domain> --backend <host:port>` |
| `./add-service-ssl.sh ... --websocket h:p` | `soit service expose ... --websocket h:p` |
| `./add-service-ssl.sh ... --auth-basic` | `soit service expose ... --auth-basic` |
| `./add-service-ssl.sh ... --shared-cert X` | `soit service expose ... --shared-cert X` |

Los scripts originales están fuera de este repositorio, en el workspace de
infraestructura (`scripts/README-DEPRECATED.md`). No se eliminan ni se
modifican.

## Alias de compatibilidad

Además de los comandos nuevos, la raíz acepta alias ocultos:

| Alias | Equivalente |
| --- | --- |
| `soit up` / `down` / `start` / `stop` / `restart` | agregado infra + stacks |
| `soit ps` / `status` | agregado infra + stacks |
| `soit health` / `logs` / `pull` / `update` / `build` | agregado infra + stacks |
| `soit list` / `ls` / `exec` | `soit stack list` / `soit stack exec` |
| `soit certs` | `soit cert list` |
| `soit self-update` | `soit upgrade` (actualiza solo el binario) |

> `soit update` sigue siendo el actualizador agregado de **imágenes Docker**
> (infra + stacks). Para actualizar el **binario** usa `soit upgrade`.

Alias de subcomandos:

| Alias | Equivalente |
| --- | --- |
| `soit instance new` | `soit instance create` |
| `soit instance show` | `soit instance status` |
| `soit instance ls` | `soit instance list` |
| `soit stack status` | `soit stack ps` |
| `soit stack ls` | `soit stack list` |
| `soit cert ls` | `soit cert list` |
| `soit service ls` | `soit service list` |
| `soit service add` | `soit service expose` |
| `soit db ls` | `soit db list` |

Los alias de grupo: `stacks`, `infrastructure`, `instances`, `services`,
`certs`, `certificate`, `certificates`, `database`, `databases`.

## Cambios de comportamiento

### `infra` vs `stack`

Antes `soit stack up/down/start/stop/restart` operaban infra + stacks. Ahora
`soit stack ...` es solo stacks y `soit infra ...` es solo infra; los alias
de raíz (`soit up`, `soit down`, ...) mantienen el comportamiento agregado.
`soit stack up/start/restart` exigen infra corriendo salvo `--with-infra`.

### `odoo.conf`: `logfile`

Antes, los stacks podían usar:

```ini
logfile = /var/log/odoo/odoo.log
```

Ahora los archivos nuevos usan:

```ini
logfile = /dev/stdout
```

Así `soit stack logs <stack>` muestra los logs de Odoo. Los `odoo.conf`
gestionados con el valor legacy se migran la próxima vez que se ejecuta
`instance create`. Los archivos no gestionados se respetan; usa `--force` si
quieres sobrescribirlos (con backup).

### `odoo.conf`: `http_interface`

Odoo 20 en Docker escucha solo en `127.0.0.1` por defecto. Los archivos nuevos
incluyen:

```ini
http_interface = 0.0.0.0
```

Los `odoo.conf` gestionados que no la tengan se actualizan la próxima vez que
se ejecuta `instance create`; reinicia el stack para aplicarla.

### Inicialización de Odoo

Antes, un fallo solo mostraba `exited with code 255`. Ahora:

- La inicialización se ejecuta con `--logfile=/dev/stderr`.
- SOIT captura la salida y resume la última línea significativa.
- Ignora el aviso benigno `Can't find .pfb for face 'Courier'`.
- Añade hints con comandos exactos para investigar.
- `--skip-init` permite crear la instancia y restaurar un dump después.

### Timer de certificados

Antes, un cron fijo recargaba nginx a las 03:30 sin comprobar si había
cambios. Ahora:

- `soit cert install-timer` escribe `/etc/cron.d/soit-cert-reload`.
- El timer llama a `soit cert reload-if-changed`.
- Solo recarga nginx si un certificado cambió de `mtime`.
- La frecuencia se ajusta con `--every-minutes` (15 por defecto).

Si tienes el cron legacy, puedes eliminarlo después de instalar el nuevo:

```bash
sudo soit cert install-timer
sudo rm -f /etc/cron.d/odoo-nginx-reload   # revisa antes de borrar
```

### Archivos gestionados

Los archivos que SOIT genera llevan:

```text
# managed-by: soit
```

Si un archivo existente no lo lleva, SOIT no lo sobrescribe. Esto es
intencional para no pisar personalizaciones. Para migrar un archivo manual:

1. Revisa el diff.
2. Haz backup.
3. Ejecuta con `--force` o añade el marcador.

### `restore.sh`

El restore legacy usaba un nombre fijo dentro del contenedor, pasaba
`PGPASSWORD` por entorno/argv y ejecutaba `--clean --if-exists` siempre. SOIT:

- Hace streaming del dump por stdin.
- Extrae a `.soit/tmp/restore-*`.
- Usa `--on-exists=fail|skip|replace` (default `fail`).
- Verifica el número de tablas.
- Sincroniza el filestore en Go.
- No expone la contraseña.

### `add-service-ssl.sh`

El script legacy añadía el prefijo `odoo-` al backend, escribía `.htpasswd` en
una ruta no montada y duplicaba `set $backend`. SOIT usa el backend tal cual,
escribe `nginx/conf.d/.htpasswd` y genera un vhost válido.

## Checklist de migración

- [ ] Instala SOIT y ejecuta `soit doctor`.
- [ ] Revisa `soit config show` y `soit config validate`.
- [ ] Comprueba que `POSTGRES_PASSWORD` y `ACME_EMAIL` están bien.
- [ ] Ejecuta `soit infra ps`, `soit stack ps` y `soit stack health --check`.
- [ ] Prueba un `instance create --dry-run` sobre una instancia existente.
- [ ] Ejecuta `instance create` para migrar `odoo.conf` gestionados.
- [ ] Instala el timer nuevo y retira el cron legacy.
- [ ] Revisa `soit cert list` y `soit cert status --check`.
- [ ] Prueba `soit db restore` en staging antes de producción.
- [ ] Documenta los alias que uses en tus scripts.

## Ver también

- [Instalación y primeros pasos](Instalacion-y-Primeros-Pasos)
- [Configuración](Configuracion)
- [TLS y certificados](TLS-y-Certificados)
- [Novedades](Novedades)
