#!/usr/bin/env bash
#
# Kept for existing setups. The teardown now lives in the PHP CLI so it runs
# the same on macOS, Linux and Windows:
#
#   php .tether/tether system:stop [--coach]
#
exec php "$(cd "$(dirname "$0")/.." && pwd -P)/tether" system:stop "$@"
