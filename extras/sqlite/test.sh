#!/usr/bin/env bash
# Offline local test runner for optional native std/sqlite.
# Compiles and runs extras/sqlite/sqlite_suite.kern against temporary data
# across available compiler build paths (Go reference compiler and self-hosted
# compiler, debug and release, plus an AddressSanitizer/UBSan pass).
#
# Environment knobs:
#   KERN_SELF                     Path to self-hosted kern binary (auto-detected if unset)
#   KERN_SQLITE_SKIP_ASAN=1       Skip the ASan/UBSan run
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
bridge="$root/extras/sqlite/sqlite_bridge.c"
suite="$root/extras/sqlite/sqlite_suite.kern"
schema="$root/extras/sqlite/schema.sql"
runtime="$root/runtime/hosted/src/kern_rt.c"

sqlite_cflags=()
sqlite_libs=(-lsqlite3)
if command -v pkg-config >/dev/null 2>&1 && pkg-config --exists sqlite3 2>/dev/null; then
    # shellcheck disable=SC2207
    sqlite_cflags=($(pkg-config --cflags sqlite3))
    # shellcheck disable=SC2207
    sqlite_libs=($(pkg-config --libs sqlite3))
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "==> Checking C bridge ($bridge)"
clang -std=c11 -Wall -Wextra -Werror -pedantic ${sqlite_cflags[@]+"${sqlite_cflags[@]}"} -c "$bridge" -o "$tmp/sqlite_bridge.o"

run_case() {
    local label=$1
    local bin=$2
    local work="$tmp/data-$label"
    mkdir -p "$work"
    echo "==> Running $label"
    "$bin" "$work" "$schema"
}

tested=0

# --- Path 1: Go reference compiler ---
if command -v go >/dev/null 2>&1; then
    echo "==> Building Go reference compiler"
    go_kern="$tmp/kern-go"
    (cd "$root" && go build -o "$go_kern" ./cmd/kern)

    echo "==> Go compiler: check"
    "$go_kern" check --human "$suite"

    for mode in debug release; do
        opt_flag=-O0
        rt_defs=()
        if [[ $mode == release ]]; then
            opt_flag=-O2
            rt_defs=(-DKERN_RELEASE)
        fi
        echo "==> Go compiler: emit-asm ($mode) + clang link"
        asm_json="$tmp/go-$mode.json"
        asm_s="$tmp/go-$mode.s"
        "$go_kern" emit-asm --opt="$mode" "$suite" > "$asm_json"
        python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); assert d["ok"], d; open(sys.argv[2],"w").write(d["result"]["asm"])' "$asm_json" "$asm_s"
        bin="$tmp/suite-go-$mode"
        clang -Wno-override-module -ffp-model=strict -fno-omit-frame-pointer \
            "$opt_flag" ${rt_defs[@]+"${rt_defs[@]}"} ${sqlite_cflags[@]+"${sqlite_cflags[@]}"} \
            "$asm_s" "$runtime" "$bridge" "${sqlite_libs[@]}" -lpthread -lm -o "$bin"
        run_case "go-$mode" "$bin"
        tested=$((tested + 1))
    done

    if [[ ${KERN_SQLITE_SKIP_ASAN:-0} != 1 ]]; then
        echo "==> Go compiler: emit-llvm (debug) + ASan/UBSan link"
        go_ll="$tmp/go-debug.ll"
        # `kern build` does not yet link external libraries (-lsqlite3), so the
        # link step is expected to fail after writing --emit-llvm.
        "$go_kern" build --opt=debug --emit-llvm="$go_ll" -o "$tmp/unused-go-bin" "$suite" >/dev/null 2>&1 || true
        if [[ ! -s $go_ll ]]; then
            echo "ERROR: Go compiler did not emit $go_ll" >&2
            exit 1
        fi
        bin="$tmp/suite-go-asan"
        clang -Wno-override-module -ffp-model=strict -fno-omit-frame-pointer \
            -O0 -g -fsanitize=address,undefined -fno-sanitize-recover=undefined \
            ${sqlite_cflags[@]+"${sqlite_cflags[@]}"} \
            "$go_ll" "$runtime" "$bridge" "${sqlite_libs[@]}" -lpthread -lm -o "$bin"
        run_case "go-asan" "$bin"
        tested=$((tested + 1))
    fi
else
    echo "NOTE: go not found on PATH; skipping Go compiler build path" >&2
fi

# --- Path 2: Self-hosted compiler ---
self_kern=${KERN_SELF:-""}
if [[ -z $self_kern ]]; then
    if [[ -x "$root/dist/bootstrap/kern-self" ]]; then
        self_kern="$root/dist/bootstrap/kern-self"
    elif [[ -x "$root/dist/bootstrap/kern-front" ]]; then
        self_kern="$root/dist/bootstrap/kern-front"
    elif command -v kern >/dev/null 2>&1; then
        self_kern=$(command -v kern)
    fi
fi

if [[ -n $self_kern ]]; then
    echo "==> Self-hosted compiler: $self_kern"
    echo "==> Self-hosted compiler: resolve & types"
    "$self_kern" resolve --std "$root/std" "$suite" >/dev/null
    "$self_kern" types --std "$root/std" "$suite" >/dev/null

    for mode in debug release; do
        opts=()
        if [[ $mode == release ]]; then opts+=(--release); fi
        bin="$tmp/suite-self-$mode"
        KERN_FRONT="$self_kern" "$root/scripts/selfhost-build.sh" -o "$bin" --sqlite ${opts[@]+"${opts[@]}"} "$suite"
        run_case "self-$mode" "$bin"
        tested=$((tested + 1))
    done
    if [[ ${KERN_SQLITE_SKIP_ASAN:-0} != 1 ]]; then
        bin="$tmp/suite-self-asan"
        KERN_FRONT="$self_kern" "$root/scripts/selfhost-build.sh" -o "$bin" --sqlite --sanitize=address "$suite"
        run_case "self-asan" "$bin"
        tested=$((tested + 1))
    fi
else
    echo "NOTE: no self-hosted kern binary found (set KERN_SELF or install kern); skipping self-hosted path" >&2
fi

if [[ $tested -eq 0 ]]; then
    echo "ERROR: neither Go nor self-hosted Kern compiler was available" >&2
    exit 1
fi

echo "==> All $tested std/sqlite native build/run configurations passed."
