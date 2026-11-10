# Instalación y primeros pasos

## Requisitos

| Componente | Requisito |
| --- | --- |
| SO | Linux o macOS (`amd64` / `arm64`). Windows no está soportado en releases. |
| Go | 1.27.3 o superior para compilar desde fuente. |
| Docker | Docker Engine/Desktop con el plugin `docker compose`. |
| Infraestructura | Una raíz con `docker-compose.infra.yml` y, opcionalmente, `stacks/`. |
| Red | Puertos 80/443 si vas a emitir certificados con HTTP-01. |

No hacen falta `dig`, `date -d`, `xargs -r`, `tac` ni `rsync`: SOIT resuelve
DNS, fechas y copias con Go y con las APIs de Docker/PostgreSQL.

## Instalar el binario

### Desde fuente

```bash
git clone https://github.com/mjavint/soit.git
cd soit

make build          # ./bin/soit
make install        # instala en $GOBIN (normalmente ~/go/bin)

./bin/soit install  # copia el binario a un directorio del PATH
```

`soit install` no usa red ni `sudo`. Como root prefiere `/usr/local/bin` si es
escribible; como usuario normal prefiere `~/.local/bin` o `~/bin` si ya están
en `PATH`. Si el directorio no está en `PATH`, imprime la línea exacta
`export PATH=...`. Usa `--dir` para elegir otro destino:

```bash
soit install --dir ~/.local/bin
sudo soit install --dir /usr/local/bin
```

También puedes compilar directamente:

```bash
go build -trimpath -o ./bin/soit ./cmd/soit
```

La versión, el commit y la fecha se inyectan con `-ldflags` en `make build`.
Si compilas a mano sin esos flags, `soit --version` mostrará `dev`.

### Desde un release

Descarga el archivo correspondiente a tu plataforma desde
[GitHub Releases](https://github.com/mjavint/soit/releases):

```text
soit_<version>_linux_amd64.tar.gz
soit_<version>_linux_arm64.tar.gz
soit_<version>_darwin_amd64.tar.gz
soit_<version>_darwin_arm64.tar.gz
checksums.txt
```

Verifica el checksum y coloca el binario en tu `PATH`:

```bash
sha256sum -c checksums.txt --ignore-missing
tar -xzf soit_*_darwin_arm64.tar.gz
sudo install -m 0755 soit /usr/local/bin/soit
```

En macOS puedes usar `shasum -a 256` en lugar de `sha256sum`.

No hay instalador `curl | sh`: descarga el archivo, verifica el checksum y
coloca el binario manualmente, o usa `soit install` desde un binario ya
existente.

## Actualizar el binario

`soit upgrade` actualiza **solo el binario** desde GitHub Releases. No
confundirlo con `soit update`, que actualiza las imágenes Docker de la
infraestructura y los stacks.

```bash
soit upgrade --check        # exit 3 si hay una versión estable más nueva
soit upgrade                # descarga, verifica SHA-256 y reemplaza
soit upgrade --dry-run      # muestra versión y asset sin escribir
soit upgrade --prerelease   # incluye release candidates
soit upgrade --version v0.1.0
sudo soit upgrade           # si el binario está en /usr/local/bin
```

La release debe publicar `checksums.txt`; si falta o el SHA-256 no coincide,
la actualización se aborta. El binario se resuelve a través de symlinks y se
reemplaza con un rename atómico. El alias `soit self-update` es equivalente.

Variables opcionales:

| Variable | Uso |
| --- | --- |
| `GITHUB_TOKEN` / `SOIT_GITHUB_TOKEN` | Subir el rate limit de la API de GitHub. |
| `SOIT_UPDATE_REPO` | Repositorio alternativo `owner/name` (default `mjavint/soit`). |
| `SOIT_UPDATE_API_URL` | API alternativa (GitHub Enterprise o tests). |

## La raíz de infraestructura

SOIT puede generar el `docker-compose.infra.yml` inicial con
`soit infra init ./odoo-infra`. Si la raíz ya existe, SOIT la descubre, la
valida y opera sobre ella.

La raíz se busca en este orden:

1. `--root <ruta>`.
2. La variable `SOIT_ROOT`.
3. El directorio actual y todos sus padres.
4. Un subdirectorio `odoo-infra/` mientras se sube por el árbol.

```bash
cd odoo-infra && soit doctor
cd .. && soit doctor                         # también encuentra odoo-infra/
soit --root /srv/odoo-infra doctor
SOIT_ROOT=/srv/odoo-infra soit doctor
```

La raíz debe contener `docker-compose.infra.yml`. A partir de ahí SOIT usa esta
estructura:

```text
odoo-infra/
├── docker-compose.infra.yml
├── .env                     # generado por `soit infra init` (0600)
├── .env.example
├── .gitignore
├── stacks/
│   ├── .order
│   └── <stack>/
│       ├── docker-compose.yml
│       ├── odoo.conf
│       ├── data/            # filestore y datos persistentes
│       └── addons/
├── nginx/
│   ├── conf.d/
│   │   └── .disabled/
│   └── conf.d/.htpasswd
├── certbot/
│   ├── conf/
│   └── www/
└── .soit/                   # estado interno de SOIT
    ├── backups/
    ├── logs/
    ├── secrets/
    ├── tmp/
    └── soit.lock
```

`.soit/` se crea con permisos `0700`. Los backups de archivos gestionados se
guardan en `.soit/backups/` y los logs de restore en `.soit/logs/`.

## Configurar el `.env`

Antes de arrancar nada, revisa el `.env` de la raíz. Las claves que SOIT
realmente usa son:

```dotenv
PROJECT_NAME=odoo-infra
POSTGRES_USER=odoo
POSTGRES_PASSWORD=cambia-esto
PG_VERSION=16
ACME_EMAIL=ops@example.com
```

`POSTGRES_PASSWORD` es obligatoria. `ACME_EMAIL` puede llamarse `EMAIL` por
compatibilidad. La versión de Odoo **no** va aquí: se pasa por instancia con
`--odoo-version`.

Puedes usar un archivo alternativo:

```bash
soit --env-file .env.staging config show
```

La precedencia es: **flags > variables de ambiente > `.env` > defaults**.
`soit config show` redacta secretos y `soit config validate` comprueba los
requeridos.

## Primer diagnóstico

```bash
soit --version
soit doctor
soit config validate
```

`soit doctor` es de solo lectura. Comprueba Docker/Compose, permisos de la
raíz y del `.env`, la red compartida, servicios de infra, certificados, el
timer de renovación, imágenes `:latest` sin pin y secretos en claro. Con
`--strict`, los avisos hacen que salga con código 3.

Si algo falla, revisa [Troubleshooting](Troubleshooting) antes de seguir.

## Primera infraestructura desde cero

El orden recomendado es:

```bash
# 1. Si partes de cero, crea el árbol (no necesita Docker)
soit infra init ./odoo-infra
cd ./odoo-infra

# 2. Diagnóstico
soit doctor
soit config validate

# 3. Arrancar db, nginx, certbot y demás servicios de infra
soit infra up

# 4. Crear la primera instancia Odoo 18
soit instance create odoo18.example.com --odoo-version 18.0

# 5. Verificar
soit instance list
soit instance status odoo18
soit stack health --wait --check
curl -I https://odoo18.example.com
```

`instance create` deriva el nombre del stack del primer label del dominio:
`odoo18.example.com` → stack `odoo18`. Los guiones se convierten en guiones
bajos (`odoo-18.example.com` → `odoo_18`). Puedes ver el nombre exacto en la
salida del comando o con `soit instance list`.

### Variantes útiles

```bash
# Plan sin mutar nada
soit --dry-run instance create odoo18.example.com --odoo-version 18.0

# Staging privado: sin DNS ni TLS, solo stack + base de datos
soit instance create staging.example.com \
  --odoo-version 18.0 --skip-dns --skip-tls

# Nombre de stack, base de datos y workers explícitos
soit instance create odoo18.example.com \
  --odoo-version 18.0 --stack odoo18 --db ydr_prod --workers 8

# No inicializar la base: se restaurará un dump después
soit instance create demo.example.com \
  --odoo-version 17.0 --skip-init --skip-dns --skip-tls
```

## Siguientes pasos

- [Configuración](Configuracion): flags globales, secretos, JSON y códigos de
  salida.
- [Instancias Odoo](Instancias-Odoo): qué hace exactamente `instance create`,
  inicialización y diagnóstico.
- [Bases de datos y restore](Bases-de-Datos-y-Restore): restaurar un backup
  Odoo en una instancia recién creada.
- [TLS y certificados](TLS-y-Certificados): emisión, renovación y timer.
- [Operación y runbook](Operacion-y-Runbook): rutinas de producción.

## Completions del shell

```bash
# Bash
soit completion bash > /etc/bash_completion.d/soit

# Zsh (en una ruta de tu $fpath)
soit completion zsh > "${fpath[1]}/_soit"

# Fish
soit completion fish > ~/.config/fish/completions/soit.fish
```

`soit completion` es el único comando que acepta `-o plain` además de la tabla
por defecto.
