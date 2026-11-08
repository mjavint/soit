# Wiki de SOIT

Esta carpeta contiene la wiki de SOIT en Markdown. Está pensada para
publicarse como **GitHub Wiki** del repositorio
[`mjavint/soit`](https://github.com/mjavint/soit), pero también se puede leer
directamente desde el repositorio.

## Índice para lectura en el repositorio

- [Home](Home.md)
- [Instalación y primeros pasos](Instalacion-y-Primeros-Pasos.md)
- [Configuración](Configuracion.md)
- [Referencia de comandos](Referencia-de-Comandos.md)
- [Infraestructura](Infraestructura.md)
- [Instancias Odoo](Instancias-Odoo.md)
- [Stacks y servicios](Stacks-y-Servicios.md)
- [Bases de datos y restore](Bases-de-Datos-y-Restore.md)
- [Backups](Backups.md)
- [TLS y certificados](TLS-y-Certificados.md)
- [Operación y runbook](Operacion-y-Runbook.md)
- [Troubleshooting](Troubleshooting.md)
- [Arquitectura](Arquitectura.md)
- [CI y releases](CI-y-Releases.md)
- [Preguntas frecuentes](Preguntas-Frecuentes.md)
- [Migración y alias](Migracion-y-Alias.md)
- [Novedades](Novedades.md)

## Publicar en GitHub Pages (CI)

La wiki se despliega automáticamente con GitHub Pages mediante
`.github/workflows/wiki-pages.yml`. El workflow construye `docs/wiki/` con
Jekyll y publica el sitio en:

```text
https://mjavint.github.io/soit/
```

Para desplegar:

1. Sube cambios a `main` que toquen `docs/wiki/**`.
2. O ejecuta el workflow manualmente desde **Actions → wiki-pages → Run workflow**.
3. En **Settings → Pages**, selecciona **GitHub Actions** como origen.

## Publicar en GitHub Wiki

GitHub mantiene la wiki en un repositorio Git separado. Para publicar esta
documentación:

```bash
# 1. Clonar el repositorio de la wiki (debe existir la primera página en GitHub)
git clone https://github.com/mjavint/soit.wiki.git
cd soit.wiki

# 2. Copiar las páginas y el sidebar
cp /ruta/a/soit/docs/wiki/*.md .
rm -f README.md          # README.md es solo para el repo; GitHub Wiki usa Home.md

# 3. Revisar y publicar
git add .
git commit -m "docs: actualizar wiki de SOIT"
git push origin master
```

Notas:

- En GitHub Wiki, `Home.md` es la portada y `_Sidebar.md` la barra lateral.
- Los enlaces internos de las páginas usan el formato de wiki
  `[Texto](Pagina-Sin-Extension)` como texto literal (sin `.md`). En el
  repositorio, GitHub no resuelve esos enlaces; para eso está el índice de
  arriba con rutas `.md`.
- Si renombras una página, actualiza `_Sidebar.md` y los enlaces entrantes.
- `README.md` no se copia a la wiki: es la guía de publicación y el índice
  para el repositorio.

## Convenciones

- Los comandos y flags se escriben en bloques `bash` o `text`.
- Los ejemplos usan dominios `example.com`; reemplázalos por los reales.
- Las advertencias destructivas van marcadas con **⚠️**.
- La fuente de verdad de flags es `soit <comando> --help`; si esta wiki y el
  binario difieren, gana el binario.
