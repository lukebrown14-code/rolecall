#!/bin/sh
# Mechanical Go checks shared by CI and the pre-commit hook.
set -eu
cd "$(dirname "$0")/.."

unformatted=$(gofmt -l cmd internal)
if [ -n "$unformatted" ]; then
  echo "gofmt needed:"; echo "$unformatted"; exit 1
fi

# ADR-0003: internal/process/process.go is the only process launch boundary. The forbidigo rule in .golangci.yml is the thorough check
# (it sees through types); this grep is the fallback for machines without golangci-lint.
launches=$(grep -rln 'exec.Command\|CombinedOutput\|c.Run()' --include='*.go' --exclude-dir=.claude . | grep -v '_test\.go$' | grep -vE '^\./internal/process/process\.go$' || true)
if [ -n "$launches" ]; then
  echo "process launch outside internal/process (ADR-0003):"; echo "$launches"; exit 1
fi

# The Python scripts these names belong to are deleted. A Go comment may say a function was
# "ported from" one; any other mention points a reader at nothing.
deleted=$(grep -rnE 'check-jobs\.py|sweep\.py --test-source|build\.py|adfacts\.py|meta\.py|import_csv\.py|sync-github\.py' --include='*.go' --exclude-dir=.claude . | grep -v 'ported from' || true)
if [ -n "$deleted" ]; then
  echo "comment names a deleted script (say \"ported from\" or drop it):"; echo "$deleted"; exit 1
fi

go vet ./...
# CI installs golangci-lint and runs it as its own step; skip the second pass.
if [ -n "${CI:-}" ]; then
  echo "golangci-lint runs as its own CI step; skipping here"
elif command -v golangci-lint >/dev/null; then
  golangci-lint run ./...
else
  echo "golangci-lint not installed; skipping"
fi
