#!/usr/bin/env bash
# Copy the m9m skills from .claude/skills (the source of truth) into the
# Claude Code plugin at integrations/claude-code/skills.
#
# The plugin needs real copies, not symlinks, because Claude Code copies
# plugins into its cache. Run this after editing any skill;
# `go test ./integrations/` fails while the copies are out of date.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
src="$root/.claude/skills"
dst="$root/integrations/claude-code/skills"

mkdir -p "$dst"

# Remove plugin skills that no longer exist at the source.
for dir in "$dst"/*/; do
  [ -d "$dir" ] || continue
  name="$(basename "$dir")"
  if [ ! -d "$src/$name" ]; then
    rm -rf "${dst:?}/$name"
    echo "removed $name"
  fi
done

for dir in "$src"/m9m-*/; do
  name="$(basename "$dir")"
  rm -rf "${dst:?}/$name"
  cp -R "$dir" "$dst/$name"
  echo "synced $name"
done
