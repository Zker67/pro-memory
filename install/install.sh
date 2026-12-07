#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

BIN_DIR="${PRO_MEMORY_BIN_DIR:-$HOME/.local/bin}"
SKILL_TARGET="${PRO_MEMORY_SKILL_TARGET:-}"
SKIP_SKILL=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --bin-dir)      BIN_DIR="$2"; shift 2 ;;
    --skill-target) SKILL_TARGET="$2"; shift 2 ;;
    --skip-skill)   SKIP_SKILL=1; shift ;;
    -h|--help)
      echo "Usage: install.sh [--bin-dir <dir>] [--skill-target <dir>] [--skip-skill]"
      exit 0
      ;;
    *) echo "Unknown option: $1" >&2; exit 2 ;;
  esac
done

mkdir -p "$BIN_DIR"
OUT_BIN="$BIN_DIR/pro-memory"

echo "Building pro-memory -> $OUT_BIN"
(cd "$REPO_ROOT" && go build -trimpath -ldflags "-s -w" -o "$OUT_BIN" ./cmd/pro-memory)
chmod +x "$OUT_BIN"

if [ "$SKIP_SKILL" -eq 0 ]; then
  if [ -z "$SKILL_TARGET" ]; then
    if [ -n "${CODEX_HOME:-}" ]; then
      SKILL_TARGET="$CODEX_HOME/skills"
    else
      SKILL_TARGET="$HOME/.codex/skills"
    fi
  fi
  mkdir -p "$SKILL_TARGET"
  DEST="$SKILL_TARGET/pro-memory"
  rm -rf "$DEST"
  cp -R "$REPO_ROOT/skills/pro-memory" "$SKILL_TARGET/"
  echo "Installed skill -> $DEST"
fi

echo ""
echo "Done. Next steps:"
echo "  1. Ensure $BIN_DIR is in your PATH."
echo "  2. Run: pro-memory setup"
echo "  3. Run: pro-memory doctor"
echo "  4. Optional: pro-memory hooks install --host all --dry-run"
