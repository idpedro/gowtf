#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

LINT=(go tool -modfile=tools/go.mod golangci-lint run)
probes=()
probe_dirs=(internal/modules/zzprobe internal/modules/workflows/zzprobe internal/modules/nodes/httpx internal/modules/nodes/sendmailx)
cleanup() { rm -f "${probes[@]}"; rm -rf "${probe_dirs[@]}"; }
trap cleanup EXIT

failed=0

expect() {
  local name=$1 file=$2 want=$3
  shift 3
  local out
  if out=$("$@" 2>&1); then
    echo "FAIL  $name: passed, but the rule should have rejected it"
    failed=1
  elif grep -q -- "$want" <<<"$out"; then
    echo "ok    $name"
  else
    echo "FAIL  $name: failed for another reason:"
    sed 's/^/        /' <<<"$out"
    failed=1
  fi
  rm -f "$file"
}

probe() {
  probes+=("$1")
  printf '%s\n' "$2" >"$1"
}

M=github.com/idpedro/gowtf/internal

f=internal/modules/nodes/zz_probe.go
probe $f "package nodes
import _ \"$M/modules/events\""
expect "nodes is a leaf module" $f "depguard" "${LINT[@]}" ./internal/modules/nodes/...

f=internal/modules/events/zz_probe.go
probe $f "package events
import _ \"$M/modules/engine/internal/kernel\""
expect "a module's internal/ is private (compiler)" $f "use of internal package" go build ./internal/modules/events/...

f=internal/modules/history/zz_probe.go
probe $f "package history
import _ \"$M/modules/workflows\""
expect "history reads only from the engine" $f "depguard" "${LINT[@]}" ./internal/modules/history/...

f=internal/modules/engine/zz_probe.go
probe $f "package engine
import _ \"$M/modules/identity\""
expect "modules read the caller from platform/auth" $f "depguard" "${LINT[@]}" ./internal/modules/engine/...

f=internal/modules/identity/zz_probe.go
probe $f "package identity
import _ \"$M/modules/events\""
expect "identity depends on no other module" $f "depguard" "${LINT[@]}" ./internal/modules/identity/...

mkdir -p internal/modules/workflows/zzprobe
f=internal/modules/workflows/zzprobe/zz_probe.go
probe $f "package zzprobe
import _ \"$M/modules/engine\""
expect "workflows does not know the engine" $f "depguard" "${LINT[@]}" ./internal/modules/workflows/zzprobe/...

mkdir -p internal/modules/zzprobe
f=internal/modules/zzprobe/zz_probe.go
probe $f "package zzprobe
import _ \"$M/app\""
expect "modules do not reach the composition root" $f "depguard" "${LINT[@]}" ./internal/modules/zzprobe/...

f=internal/platform/logx/zz_probe.go
probe $f "package logx
import _ \"$M/modules/events\""
expect "platform knows no business module" $f "depguard" "${LINT[@]}" ./internal/platform/logx/...

f=internal/modules/engine/internal/kernel/zz_probe.go
probe $f "package kernel
import _ \"net/http\""
expect "kernel does no I/O" $f "depguard" "${LINT[@]}" ./internal/modules/engine/internal/kernel/...

f=internal/modules/engine/internal/kernel/zz_probe.go
probe $f "package kernel

import \"time\"

func Now() time.Time { return time.Now() }"
expect "kernel does not read the clock" $f "forbidigo" "${LINT[@]}" ./internal/modules/engine/internal/kernel/...

f=internal/modules/engine/internal/kernel/zz_probe.go
probe $f "package kernel
import _ \"$M/modules/workflows\""
expect "kernel owns its types" $f "depguard" "${LINT[@]}" ./internal/modules/engine/internal/kernel/...

f=internal/modules/engine/internal/kernel/zz_probe.go
probe $f "package kernel
import _ \"log/slog\""
expect "kernel does not log" $f "depguard" "${LINT[@]}" ./internal/modules/engine/internal/kernel/...

f=internal/modules/nodes/trigger/zz_probe.go
probe $f "package trigger
import _ \"net/http\""
expect "compute nodes do no I/O" $f "depguard" "${LINT[@]}" ./internal/modules/nodes/...

f=internal/modules/nodes/condition/zz_probe.go
probe $f "package condition

import \"time\"

func Now() time.Time { return time.Now() }"
expect "compute nodes do not read the clock" $f "forbidigo" "${LINT[@]}" ./internal/modules/nodes/...

mkdir -p internal/modules/nodes/httpx
f=internal/modules/nodes/httpx/zz_probe.go
probe $f "package httpx
import _ \"net\""
expect "only the http and sendmail nodes do network I/O (httpx)" $f "depguard" "${LINT[@]}" ./internal/modules/nodes/...

mkdir -p internal/modules/nodes/sendmailx
f=internal/modules/nodes/sendmailx/zz_probe.go
probe $f "package sendmailx

import _ \"net/smtp\""
expect "only the http and sendmail nodes do network I/O (sendmailx)" $f "depguard" "${LINT[@]}" ./internal/modules/nodes/...

f=internal/modules/nodes/http/zz_probe.go
probe $f "package http
import _ \"$M/modules/workflows\""
expect "the http node is still a leaf module" $f "depguard" "${LINT[@]}" ./internal/modules/nodes/...

f=internal/modules/nodes/sendmail/zz_probe.go
probe $f "package sendmail
import _ \"$M/modules/engine\""
expect "the sendmail node is still a leaf module" $f "depguard" "${LINT[@]}" ./internal/modules/nodes/...

f=internal/modules/nodes/sendmail/zz_probe.go
probe $f "package sendmail

import \"time\"

func Now() time.Time { return time.Now() }"
expect "the sendmail node does not read the clock" $f "forbidigo" "${LINT[@]}" ./internal/modules/nodes/...

f=pkg/sdk/zz_probe.go
probe $f "package sdk
import _ \"$M/platform/config\""
expect "SDK does not leak internals" $f "depguard" "${LINT[@]}" ./pkg/sdk/...

exit $failed
