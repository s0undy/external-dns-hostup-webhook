#!/usr/bin/env bash
# Writes README.md from README.tmpl.md with the given version.
# Usage: generate_readme.sh VERSION
set -euo pipefail

version="$1"
sed "s/{{ \.Version }}/${version}/g" README.tmpl.md > README.md
echo "Generated README.md for version ${version}"
