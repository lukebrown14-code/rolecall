#!/bin/sh
# Mechanical Go checks shared by CI and the pre-commit hook.
set -eu
cd "$(dirname "$0")/.."

unformatted=$(gofmt -l cmd internal)
if [ -n "$unformatted" ]; then
  echo "gofmt needed:"; echo "$unformatted"; exit 1
fi

# ADR-0003: internal/process/process.go and internal/process/terminal/terminal.go are the
# only process launch boundary. The forbidigo rule in .golangci.yml is the thorough check
# (it sees through types); this grep is the fallback for machines without golangci-lint.
launches=$(grep -rln 'exec.Command\|tea.ExecProcess\|CombinedOutput\|c.Run()' --include='*.go' --exclude-dir=.claude . | grep -v '_test\.go$' | grep -vE '^\./internal/process/(process|terminal/terminal)\.go$' || true)
if [ -n "$launches" ]; then
  echo "process launch outside internal/process (ADR-0003):"; echo "$launches"; exit 1
fi

# Every colour lives in internal/ui/theme/theme.go, theme/inherit.go or UI-specific styles.go: no colour or escape literals anywhere else.
colours=$(grep -rnE 'lipgloss\.Color\(|"#[0-9A-Fa-f]{6}"|\\x1b\[|\\033\[' --include='*.go' --exclude-dir=.claude . | grep -v '_test\.go:' | grep -vE '^\./internal/ui/(styles\.go|theme/theme\.go|theme/inherit\.go):' || true)
if [ -n "$colours" ]; then
  echo "colour literal outside theme or UI styles:"; echo "$colours"; exit 1
fi

# The Python scripts these names belong to are deleted. A Go comment may say a function was
# "ported from" one; any other mention points a reader at nothing.
deleted=$(grep -rnE 'check-jobs\.py|sweep\.py --test-source|build\.py' --include='*.go' --exclude-dir=.claude . | grep -v 'ported from' || true)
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
