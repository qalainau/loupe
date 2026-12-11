#!/bin/sh
# Install the loupe CLI from a GitHub Release.
#   curl -fsSL https://raw.githubusercontent.com/qalainau/loupe/main/install.sh | sh
# Environment:
#   LOUPE_VERSION      version to install, e.g. 0.3.0 (default: latest release)
#   LOUPE_INSTALL_DIR  where to put the binary (default: $HOME/.local/bin)
set -eu

main() {
  repo="qalainau/loupe"

  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    MINGW* | MSYS* | CYGWIN*)
      echo "On Windows, download loupe_<version>_windows_<amd64|arm64>.zip from" >&2
      echo "https://github.com/$repo/releases/latest and put loupe.exe on your PATH." >&2
      return 0
      ;;
    *)
      echo "error: unsupported OS: $(uname -s)" >&2
      return 1
      ;;
  esac

  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    *)
      echo "error: unsupported CPU: $(uname -m)" >&2
      return 1
      ;;
  esac

  if command -v curl >/dev/null 2>&1; then
    fetch() { curl -fsSL "$1" -o "$2"; }
    fetch_stdout() { curl -fsSL "$1"; }
  elif command -v wget >/dev/null 2>&1; then
    fetch() { wget -q "$1" -O "$2"; }
    fetch_stdout() { wget -q "$1" -O -; }
  else
    echo "error: curl or wget is required" >&2
    return 1
  fi

  if command -v sha256sum >/dev/null 2>&1; then
    sha256() { sha256sum "$1" | cut -d ' ' -f 1; }
  elif command -v shasum >/dev/null 2>&1; then
    sha256() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
  else
    echo "error: sha256sum or shasum is required to verify the download" >&2
    return 1
  fi

  version="${LOUPE_VERSION:-}"
  version="${version#v}"
  if [ -z "$version" ]; then
    # The releases/latest page redirects to the tag, with no API rate limit; the API is the fallback (wget).
    tag=""
    if command -v curl >/dev/null 2>&1; then
      tag="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest" 2>/dev/null |
        sed -n 's#.*/releases/tag/\(.*\)$#\1#p')"
    fi
    if [ -z "$tag" ]; then
      tag="$(fetch_stdout "https://api.github.com/repos/$repo/releases/latest" 2>/dev/null |
        sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)" || true
    fi
    if [ -z "$tag" ]; then
      echo "error: could not find the latest release of $repo (set LOUPE_VERSION, e.g. LOUPE_VERSION=0.3.0)" >&2
      return 1
    fi
    version="${tag#v}"
  fi

  name="loupe_${version}_${os}_${arch}.tar.gz"
  base="https://github.com/$repo/releases/download/v${version}"
  install_dir="${LOUPE_INSTALL_DIR:-$HOME/.local/bin}"

  tmp="$(mktemp -d "${TMPDIR:-/tmp}/loupe-install.XXXXXX")"
  trap 'rm -rf "$tmp"' EXIT INT TERM

  echo "Downloading loupe $version ($os/$arch)"
  fetch "$base/$name" "$tmp/$name" || {
    echo "error: could not download $base/$name" >&2
    return 1
  }
  fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" || {
    echo "error: could not download $base/SHA256SUMS" >&2
    return 1
  }

  expected="$(awk -v f="$name" '{ n = $2; sub(/^\*/, "", n) } n == f { print $1; exit }' "$tmp/SHA256SUMS")"
  if [ -z "$expected" ]; then
    echo "error: $name is not listed in SHA256SUMS" >&2
    return 1
  fi
  actual="$(sha256 "$tmp/$name")"
  if [ "$expected" != "$actual" ]; then
    echo "error: sha256 mismatch for $name (expected $expected, got $actual)" >&2
    return 1
  fi

  mkdir -p "$tmp/x" "$install_dir"
  tar -xzf "$tmp/$name" -C "$tmp/x" loupe
  cp "$tmp/x/loupe" "$install_dir/loupe.new"
  chmod 755 "$install_dir/loupe.new"
  mv -f "$install_dir/loupe.new" "$install_dir/loupe"
  echo "Installed loupe $version to $install_dir/loupe"

  case ":$PATH:" in
    *":$install_dir:"*) ;;
    *) echo "Add it to your PATH: export PATH=\"$install_dir:\$PATH\"" ;;
  esac

  found=""
  for c in google-chrome google-chrome-stable chromium chromium-browser chrome; do
    if command -v "$c" >/dev/null 2>&1; then found=1; fi
  done
  if [ "$os" = darwin ]; then
    for c in "Google Chrome" Chromium "Brave Browser" "Microsoft Edge"; do
      if [ -d "/Applications/$c.app" ]; then found=1; fi
    done
  fi
  if [ -z "$found" ]; then
    echo "Note: Chrome or Chromium was not found. Loupe uses the Chrome on your machine; install it (or set LOUPE_CHROME) before running audits."
  fi
}

main "$@"
