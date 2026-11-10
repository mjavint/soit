# SOIT — Wiki

SOIT (**Secure Odoo Infra Tools**) es un binario Go único para operar una
infraestructura Docker de Odoo: `docker-compose.infra.yml` más
`stacks/*/docker-compose.yml`.

La idea central es sencilla: **inspeccionar, planear y aplicar solo
diferencias**. Un comando mutante vuelve a leer el estado real (archivos,
contenedores, base de datos, certificados), calcula lo que falta o cambió y
solo escribe o recarga nginx cuando hace falta.

```text
soit install                 # copia el binario a un directorio del PATH
soit upgrade --check         # ¿hay una versión nueva del binario?
soit doctor
soit infra init ./odoo-infra
soit infra up
soit instance create odoo18.example.com --odoo-version 18.0
soit instance status odoo18
```

> La CLI y `soit <comando> --help` están en inglés. Esta wiki está en español
> y añade el contexto operativo: cuándo usar cada comando, qué toca, qué no
> toca y cómo diagnosticar fallos.

## Empieza aquí

| Página | Cuándo leerla |
| --- | --- |
| [Instalación y primeros pasos](Instalacion-y-Primeros-Pasos) | Instalar el binario, entender la raíz de infra y crear la primera instancia. |
| [Configuración](Configuracion) | `.env`, variables de ambiente, flags globales, secretos, `--dry-run` y códigos de salida. |
| [Referencia de comandos](Referencia-de-Comandos) | Árbol completo de comandos, flags principales y alias. |
| [Infraestructura](Infraestructura) | `infra init`, ciclo de vida de infra y red compartida. |
| [Instancias Odoo](Instancias-Odoo) | `instance create`, `status`, `list`, inicialización y diagnóstico de `--init=base`. |
| [Stacks y servicios](Stacks-y-Servicios) | Ciclo de vida de stacks, logs, `exec`, `compose` y sitios nginx genéricos. |
| [Bases de datos y restore](Bases-de-Datos-y-Restore) | `db list/create/drop/backup` y restauración de backups Odoo. |
| [Backups](Backups) | ZIP de BD + filestore, infra, stacks y backups completos de configuración. |
| [TLS y certificados](TLS-y-Certificados) | Certbot, renovación, timer del host y recarga de nginx. |
| [Operación y runbook](Operacion-y-Runbook) | Rutinas diarias, despliegues, backups, incidentes y automatización. |
| [Troubleshooting](Troubleshooting) | Errores frecuentes, incluido el aviso `Can't find .pfb...` y `exited with code 255`. |
| [Arquitectura](Arquitectura) | Cómo está organizado el código, el runner, la UI y la idempotencia. |
| [CI y releases](CI-y-Releases) | Plataformas soportadas, GitHub Actions, GoReleaser y publicación. |
| [Preguntas frecuentes](Preguntas-Frecuentes) | Respuestas cortas a dudas habituales. |
| [Migración y alias](Migracion-y-Alias) | Scripts legacy, alias antiguos y migración de `odoo.conf`. |
| [Novedades](Novedades) | Cambios recientes de comportamiento y ergonomía. |

## Flujo mínimo

```bash
# 0. Instalar/actualizar el binario (opcional)
soit install
soit upgrade --check

# 1. Diagnóstico de la infraestructura
soit doctor
soit config validate

# 2. Arrancar infraestructura (db, nginx, certbot)
soit infra up

# 3. Crear/converger una instancia
soit instance create odoo18.example.com --odoo-version 18.0

# 4. Verificar
soit instance status odoo18
soit stack health --wait --check
curl -I https://odoo18.example.com
```

## Contrato de idempotencia

- **Leer antes de escribir.** Los archivos generados llevan el marcador
  `# managed-by: soit`. Un archivo distinto sin marcador se deja intacto
  salvo que se pase `--force`.
- **Escrituras atómicas.** Se escribe a un temporal en el mismo directorio, se
  hace `fsync` y se renombra. La versión anterior queda en
  `.soit/backups/` (se conservan las últimas 10).
- **Sin cambios, sin escritura.** Si los bytes son iguales no hay escritura,
  no hay `nginx -t` y no hay recarga.
- **Recargas validadas.** nginx se prueba con `nginx -t`; si falla, se
  restaura el archivo y se vuelve a probar.
- **Certificados reutilizados** mientras cubran el dominio y tengan más de
  30 días. `--force` fuerza la reemisión.
- **Bases de datos creadas solo si faltan.** El restore es explícito:
  `--on-exists=fail|skip|replace`; `replace` exige `--yes`.
- **Un solo escritor.** Los comandos mutantes toman un `flock` en
  `.soit/soit.lock` (espera por defecto 15s, ajustable con
  `--lock-timeout`).
- **Dumps y contraseñas de PostgreSQL fuera de argv.** Los dumps se pasan por
  stdin a `psql`/`pg_restore`; las credenciales de la BD no aparecen en la
  línea de comandos. `--admin-passwd` sí es un flag: prefiere
  `SOIT_ODOO_ADMIN_PASSWD` o el secreto generado.

## Plataformas

- Linux y macOS, `amd64` y `arm64`.
- Windows **no** se publica en releases ni se prueba en CI.
- Runtime: Docker con el plugin Compose. No hacen falta `dig`, `date -d`,
  `xargs -r`, `tac` ni `rsync`.

## Fuentes de verdad

1. `soit <comando> --help`: sintaxis y flags exactos de la versión instalada.
2. [`USAGE.md`](https://github.com/mjavint/soit/blob/main/USAGE.md): referencia
   exhaustiva de argumentos, defaults y ejemplos.
3. Esta wiki: flujos, operación, diagnóstico y decisiones de diseño.
4. El código: `internal/cli`, `internal/instance`, `internal/runner`, etc.
