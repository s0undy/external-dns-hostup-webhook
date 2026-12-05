#!/usr/bin/env bash
# Run by goreleaser before a release: the tree must be clean, tidy and
# formatted, and static analysis must pass.
set -euo pipefail

check_git_status() {
	if [[ -n $(git status --porcelain) ]]; then
		echo "Found modified files:"
		git status --porcelain
		exit 1
	fi
}

check_git_status
go mod tidy
make fmt
check_git_status
make static-analysis
