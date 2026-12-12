#!/bin/sh
#
# Docker entrypoint: find the tether folder inside the mounted project root by
# its contents (not its name), then run its CLI with the given arguments. Lets
# tether be cloned into the project under any folder name (e.g. tether/).
#
for dir in /workspace/*/ /workspace/.*/; do
  if [ -f "${dir}tether" ] && [ -f "${dir}src/bootstrap.php" ]; then
    exec php "${dir}tether" "$@"
  fi
done
echo "tether folder not found under /workspace (clone any-loop into your project first)" >&2
exit 1
