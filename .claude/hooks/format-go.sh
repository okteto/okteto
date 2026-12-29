#!/usr/bin/env bash
# Formats the Go file of this repo that Claude just changed, with the formatters from .golangci.yml.
# Never blocks the edit: without jq or golangci-lint, or on a syntax error, it does nothing.
command -v jq >/dev/null && command -v golangci-lint >/dev/null || exit 0

file=$(jq -r '.tool_input.file_path // empty')
case "$file" in
  "$CLAUDE_PROJECT_DIR"/*.go) golangci-lint fmt "$file" >/dev/null 2>&1 ;;
esac
exit 0
