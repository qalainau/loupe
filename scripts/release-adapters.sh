#!/usr/bin/env bash
set -euo pipefail

# Usage:
#   ./scripts/release-adapters.sh <version> [--dry-run]
# Example:
#   ./scripts/release-adapters.sh 0.1.1 --dry-run
#   ./scripts/release-adapters.sh 0.1.1

if [[ $# -lt 1 ]]; then
  echo "Usage: $0 <version> [--dry-run]"
  echo "Example: $0 0.1.1"
  exit 1
fi

VERSION="${1#v}"
TAG="v${VERSION}"
DRY_RUN=false
if [[ "${2:-}" == "--dry-run" ]]; then
  DRY_RUN=true
fi

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"

echo "==> Loupe Adapters Release: ${TAG} (dry-run: ${DRY_RUN})"

# 1. Bump version in npm / RubyGems / PyPI manifests
if [[ "$DRY_RUN" == "false" ]]; then
  python3 - "$VERSION" <<'PY'
import json, pathlib, re, sys

ver = sys.argv[1]

for rel in ["adapters/nextjs/package.json", "adapters/nuxt/package.json"]:
    p = pathlib.Path(rel)
    data = json.loads(p.read_text())
    data["version"] = ver
    p.write_text(json.dumps(data, indent=2) + "\n")

gemspec = pathlib.Path("adapters/rails/loupe-rails.gemspec")
gemspec.write_text(re.sub(r'(spec\.version\s*=\s*)"[^"]+"', rf'\1"{ver}"', gemspec.read_text(), count=1))

pyproj = pathlib.Path("adapters/django/pyproject.toml")
pyproj.write_text(re.sub(r'(version\s*=\s*)"[^"]+"', rf'\1"{ver}"', pyproj.read_text(), count=1))
PY
fi

# 2. Run all adapter tests & validation
echo "==> Running adapter tests & validations..."
composer validate --no-check-publish --working-dir=adapters/filament
composer validate --no-check-publish --working-dir=adapters/laravel
node --test adapters/nextjs/index.test.mjs
node --test adapters/nuxt/index.test.mjs
ruby adapters/rails/test/manifest_builder_test.rb
python3 -m unittest adapters/django/tests/test_manifest.py

# 3. Build RubyGems & PyPI artifacts
echo "==> Building RubyGems & PyPI packages..."
rm -f adapters/rails/*.gem
(cd adapters/rails && gem build loupe-rails.gemspec)
rm -rf adapters/django/dist adapters/django/*.egg-info
(cd adapters/django && uv build)

if [[ "$DRY_RUN" == "true" ]]; then
  echo "==> Dry run complete. No git commit, tag, or registry publish was performed."
  exit 0
fi

# 4. Commit version bump and tag main repo
if [[ -n "$(git status --porcelain)" ]]; then
  git add adapters/nextjs/package.json adapters/nuxt/package.json adapters/rails/loupe-rails.gemspec adapters/django/pyproject.toml
  git commit -m "chore(adapters): release ${TAG}"
fi
git tag -f "${TAG}"
git push origin main
git push origin "${TAG}"

# 5. Subtree split & tag Packagist repos (qalainau/loupe-filament, qalainau/loupe-laravel)
echo "==> Syncing Packagist split repos (${TAG})..."
for pair in "filament:loupe-filament" "laravel:loupe-laravel"; do
  dir="${pair%%:*}"
  repo="${pair#*:}"
  SPLIT_SHA="$(git subtree split --prefix="adapters/$dir" HEAD)"
  git push "https://github.com/qalainau/${repo}.git" "${SPLIT_SHA}:refs/heads/main" --force
  git tag -f "${repo}-${TAG}" "${SPLIT_SHA}"
  git push "https://github.com/qalainau/${repo}.git" "refs/tags/${repo}-${TAG}:refs/tags/${TAG}" --force
  git tag -d "${repo}-${TAG}" >/dev/null
  echo "  ✓ Synced qalainau/${repo} @ ${TAG}"
done

# 6. Publish remaining registries (or print exact commands if env tokens are not set)
echo ""
echo "==> Next: Publish to npm / RubyGems / PyPI"
echo "  # npm (2FA prompt will appear if enabled):"
echo "  (cd ${ROOT_DIR}/adapters/nextjs && npm publish)"
echo "  (cd ${ROOT_DIR}/adapters/nuxt && npm publish)"
echo ""
echo "  # RubyGems:"
echo "  GEM_HOST_API_KEY=\"rubygems_...\" gem push ${ROOT_DIR}/adapters/rails/loupe-rails-${VERSION}.gem"
echo ""
echo "  # PyPI:"
echo "  uv publish --token \"pypi-...\" ${ROOT_DIR}/adapters/django/dist/*"
