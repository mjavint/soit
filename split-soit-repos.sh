#!/usr/bin/env bash
set -euo pipefail

# Split SOIT into:
#   - PRIVATE source repo:  ${PRIVATE_REPO:-mjavint/soit-core}
#   - PUBLIC distribution:  ${PUBLIC_REPO:-mjavint/soit} (releases + docs/Pages)
#
# This script automates local/code changes and prepares a public-repo skeleton.
# GitHub-side operations (create repos, secrets, Pages, permissions) require
# manual steps or `gh` with appropriate access; see the summary at the end.

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT"

PUBLIC_REPO="${PUBLIC_REPO:-mjavint/soit}"
PRIVATE_REPO="${PRIVATE_REPO:-mjavint/soit-core}"
PUBLIC_OWNER="${PUBLIC_REPO%%/*}"
PUBLIC_NAME="${PUBLIC_REPO##*/}"
MODULE_PATH="${MODULE_PATH:-github.com/mjavint/soit}"
OUT_DIR="${OUT_DIR:-$ROOT/dist-split}"
PUBLIC_DIR="$OUT_DIR/public"
PRIVATE_REMOTE_URL="${PRIVATE_REMOTE_URL:-https://github.com/${PRIVATE_REPO}.git}"
PUBLIC_REMOTE_URL="${PUBLIC_REMOTE_URL:-https://github.com/${PUBLIC_REPO}.git}"
export PUBLIC_REPO PRIVATE_REPO PUBLIC_OWNER PUBLIC_NAME MODULE_PATH OUT_DIR PUBLIC_DIR PRIVATE_REMOTE_URL PUBLIC_REMOTE_URL

say() { printf '\n==> %s\n' "$*"; }
warn() { printf '\n[warn] %s\n' "$*" >&2; }
die() { printf '\n[error] %s\n' "$*" >&2; exit 1; }

need() { command -v "$1" >/dev/null 2>&1 || die "missing required command: $1"; }

need git
need go
need python3

say "Configuration"
printf '  root:         %s\n' "$ROOT"
printf '  public repo:  %s\n' "$PUBLIC_REPO"
printf '  private repo: %s\n' "$PRIVATE_REPO"
printf '  module path:  %s\n' "$MODULE_PATH"
printf '  output dir:   %s\n' "$OUT_DIR"

say "1) Ensure Go module/import path is ${MODULE_PATH}"
python3 - <<'PY'
import pathlib, sys, os
old_candidates = ['github.com/mjavint/soit']
new = os.environ.get('MODULE_PATH','github.com/mjavint/soit')
count = 0
for p in pathlib.Path('.').rglob('*'):
    if '.git' in p.parts or 'dist-split' in p.parts:
        continue
    if p.is_dir():
        continue
    try:
        data = p.read_bytes()
    except Exception:
        continue
    if b'\x00' in data:
        continue
    try:
        text = data.decode('utf-8')
    except Exception:
        continue
    orig = text
    for old in old_candidates:
        if old in text:
            text = text.replace(old, new)
    if text != orig:
        p.write_text(text)
        count += 1
        print('updated', p)
print('files_changed', count)
PY
MODULE_PATH="$MODULE_PATH" python3 - <<'PY'
import os
path = 'go.mod'
new = os.environ['MODULE_PATH']
lines = open(path, encoding='utf-8').read().splitlines()
if lines and lines[0].startswith('module '):
    lines[0] = 'module ' + new
open(path,'w',encoding='utf-8').write('\n'.join(lines)+'\n')
print('go.mod module =', lines[0])
PY

say "2) go mod tidy"
go mod tidy

say "3) Configure GoReleaser to publish releases to ${PUBLIC_REPO}"
python3 - <<'PY'
from pathlib import Path
import os
owner=os.environ['PUBLIC_OWNER']; name=os.environ['PUBLIC_NAME']
p = Path('.goreleaser.yaml')
s = p.read_text()
if 'release:' in s and 'github:' not in s.split('release:',1)[1].split('\nchecksum:',1)[0]:
    s = s.replace('release:\n  draft: false', f'release:\n  github:\n    owner: {owner}\n    name: {name}\n  draft: false')
elif 'release:' not in s:
    s += f"\nrelease:\n  github:\n    owner: {owner}\n    name: {name}\n  draft: false\n  prerelease: auto\n"
else:
    # replace existing release.github block best-effort
    import re
    s = re.sub(r'release:\n(  github:\n    owner:.*\n    name:.*\n)?', f'release:\n  github:\n    owner: {owner}\n    name: {name}\n', s, count=1)
    if 'draft:' not in s.split('release:',1)[1][:200]:
        s = s.replace(f'release:\n  github:\n    owner: {owner}\n    name: {name}\n', f'release:\n  github:\n    owner: {owner}\n    name: {name}\n  draft: false\n  prerelease: auto\n', 1)
p.write_text(s)
print('updated .goreleaser.yaml')
PY

say "4) Configure CI for private-source -> public-release publishing"
python3 - <<'PY'
from pathlib import Path
p = Path('.github/workflows/ci.yml')
s = p.read_text()

# release job: use PUBLIC_REPO_TOKEN to publish to public repo
old = '''  release:
    if: startsWith(github.ref, 'refs/tags/v')
    needs: [test, smoke, cross-build, vuln]
    runs-on: ubuntu-latest
    permissions:
      contents: write
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
          cache: true
      - uses: goreleaser/goreleaser-action@v6
        with:
          distribution: goreleaser
          version: latest
          args: release --clean
        env:
          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}'''
new = '''  release:
    if: startsWith(github.ref, 'refs/tags/v')
    needs: [test, smoke, cross-build, vuln]
    runs-on: ubuntu-latest
    permissions:
      contents: read
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
          cache: true
      - uses: goreleaser/goreleaser-action@v6
        with:
          distribution: goreleaser
          version: latest
          args: release --clean
        env:
          # Token with Contents:write on the PUBLIC distribution repo
          GITHUB_TOKEN: ${{ secrets.PUBLIC_REPO_TOKEN }}
          # Optional: GITHUB_TOKEN for the private repo is not required for publishing
'''
if old in s:
    s = s.replace(old, new)
else:
    # fallback: minimal replacements
    s = s.replace('permissions:\n      contents: write', 'permissions:\n      contents: read', 1)
    s = s.replace('GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}', 'GITHUB_TOKEN: ${{ secrets.PUBLIC_REPO_TOKEN }}', 1)

# docs job remains as validation in private repo (build + index only) - keep as-is
p.write_text(s)
print('updated .github/workflows/ci.yml')
PY

say "5) Convert wiki-pages workflow to validation-only for the private repo"
python3 - <<'PY'
from pathlib import Path
p = Path('.github/workflows/wiki-pages.yml')
p.write_text(r'''name: docs-build

on:
  push:
    branches: [main]
    paths:
      - "docs/wiki/**"
      - ".github/workflows/wiki-pages.yml"
  pull_request:
    paths:
      - "docs/wiki/**"
      - ".github/workflows/wiki-pages.yml"
  workflow_dispatch:

permissions:
  contents: read

concurrency:
  group: docs-build-${{ github.ref }}
  cancel-in-progress: true

jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/jekyll-build-pages@v1
        with:
          source: ./docs/wiki
          destination: ./_site
      - uses: actions/setup-node@v4
        with:
          node-version: 22
      - name: Build search index
        run: |
          sudo npx --yes pagefind@1.6.0 --site _site
          sudo chown -R "$(id -u):$(id -g)" _site
      - name: Verify search index
        run: test -f _site/pagefind/pagefind.js
''')
print('updated .github/workflows/wiki-pages.yml (private: validation only)')
PY

say "6) Prepare public distribution repo skeleton at $PUBLIC_DIR"
rm -rf "$PUBLIC_DIR"
mkdir -p "$PUBLIC_DIR/docs" "$PUBLIC_DIR/.github/workflows"

# Copy docs
rsync -a --delete --exclude '.jekyll-cache' --exclude '_site' "$ROOT/docs/wiki/" "$PUBLIC_DIR/docs/wiki/" 2>/dev/null || cp -R "$ROOT/docs/wiki" "$PUBLIC_DIR/docs/wiki"
rm -rf "$PUBLIC_DIR/docs/wiki/.jekyll-cache" 2>/dev/null || true

# Copy user-facing docs
cp "$ROOT/USAGE.md" "$PUBLIC_DIR/USAGE.md"

# Public README
cat > "$PUBLIC_DIR/README.md" <<'EOF'
# SOIT — Secure Odoo Infra Tools

Este repositorio público distribuye **SOIT**: binarios de release, checksums y documentación.

- **Descargas y releases:** [GitHub Releases](https://github.com/mjavint/soit/releases)
- **Documentación:** https://mjavint.github.io/soit/
- **Guía de uso:** [USAGE.md](USAGE.md)

## Instalación

Descarga el archivo de tu plataforma desde [Releases](https://github.com/mjavint/soit/releases), verifica el checksum y coloca el binario en tu `PATH`:

```bash
sha256sum -c checksums.txt --ignore-missing
tar -xzf soit_<version>_<os>_<arch>.tar.gz
sudo install -m 0755 soit /usr/local/bin/soit
soit version
```

Plataformas soportadas: Linux y macOS (`amd64`, `arm64`).

## Actualización

```bash
soit upgrade --check
soit upgrade
```

`soit upgrade` actualiza el binario desde las releases publicadas en este repositorio y verifica el SHA-256 contra `checksums.txt`.

> El código fuente de SOIT se mantiene en un repositorio privado.
EOF

cat > "$PUBLIC_DIR/.gitignore" <<'EOF'
_site/
.jekyll-cache/
.jekyll-metadata
.DS_Store
EOF

# Public Pages workflow (deploy)
cat > "$PUBLIC_DIR/.github/workflows/wiki-pages.yml" <<'EOF'
name: wiki-pages

on:
  push:
    branches: [main]
    paths:
      - "docs/wiki/**"
      - ".github/workflows/wiki-pages.yml"
  workflow_dispatch:

permissions:
  contents: read
  pages: write
  id-token: write

concurrency:
  group: wiki-pages
  cancel-in-progress: false

jobs:
  deploy:
    runs-on: ubuntu-latest
    environment:
      name: github-pages
      url: ${{ steps.deployment.outputs.page_url }}
    steps:
      - uses: actions/checkout@v4
      - uses: actions/configure-pages@v5
      - uses: actions/jekyll-build-pages@v1
        with:
          source: ./docs/wiki
          destination: ./_site
      - uses: actions/setup-node@v4
        with:
          node-version: 22
      - name: Build search index
        run: |
          sudo npx --yes pagefind@1.6.0 --site _site
          sudo chown -R "$(id -u):$(id -g)" _site
      - uses: actions/upload-pages-artifact@v3
      - id: deployment
        uses: actions/deploy-pages@v4
EOF

say "7) Optional: compile check"
if [[ "${SKIP_BUILD:-0}" != "1" ]]; then
  go build ./...
  echo "go build ./... OK"
else
  warn "SKIP_BUILD=1 set; skipping build"
fi

say "Done (local preparation complete)"
cat <<EOF

Next steps (GitHub/manual):

A) PRIVATE source repo (${PRIVATE_REPO})
  1. Create private repo: ${PRIVATE_REPO}
  2. Push this repository (full history) as source:
       git remote add private ${PRIVATE_REMOTE_URL}   # or set-url
       git push private HEAD:main --tags
     (or use: git clone --mirror . /tmp/soit-mirror && push --mirror)
  3. Add secret PUBLIC_REPO_TOKEN (fine-grained PAT) with access to ${PUBLIC_REPO}:
       - Contents: Read and write (create releases/assets/tags)
       - Pages: Read and write (only if deploying Pages cross-repo; not required with public-owned Pages)
  4. Protect branches and run CI. Use tags v* in private repo to publish releases to ${PUBLIC_REPO}.
  5. Treat this private repo as the canonical place for source code changes.

B) PUBLIC distribution repo (${PUBLIC_REPO})
  1. Ensure ${PUBLIC_REPO} exists and is PUBLIC.
  2. Replace its contents with the generated skeleton:
       ${PUBLIC_DIR}
     Example:
       cd ${PUBLIC_DIR}
       git init
       git remote add origin ${PUBLIC_REMOTE_URL}
       git checkout -b main
       git add -A
       git commit -m "chore: distribution repo (releases + docs)"
       git push -u origin main --force   # CAUTION: rewrites public history/content
  3. In GitHub: Settings -> Pages -> Source: GitHub Actions. Run wiki-pages workflow.
  4. Verify https://mjavint.github.io/soit/ and Releases.
  5. Keep ${PUBLIC_REPO} without source code (docs + release assets only).

C) Verification
  - Tag in private repo -> release appears in ${PUBLIC_REPO} with .tar.gz + checksums.txt
  - soit upgrade --check / --dry-run resolves ${PUBLIC_REPO}
  - Docs deploy from ${PUBLIC_REPO}

Important:
  - Removing source from the public repo in a new commit does NOT erase past history.
    If past source must stop being public, recreate/clean the public repo history and rotate exposed secrets.
  - This script updated local files (.goreleaser.yaml, CI workflows, module path) and created ${PUBLIC_DIR}.
    Review and commit these changes in the PRIVATE source repo.
EOF
