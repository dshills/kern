#!/usr/bin/env bash
# Rehearse recovery in a source tree with no Go files or bootstrap binaries.
set -euo pipefail
if [[ $# != 0 ]]; then echo 'usage: scripts/selfhost-recovery.sh' >&2; exit 2; fi
root=$(cd "$(dirname "$0")/.." && pwd -P)
seed=${KERN_FRONT:-"$root/dist/bootstrap/kern-self"}
if [[ ! -x $seed ]]; then
    echo 'Run scripts/selfhost-rebuild.sh first or set KERN_FRONT to a trusted Kern compiler.' >&2
    exit 2
fi
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp "$seed" "$tmp/seed"
export KERN_FRONT="$tmp/seed"
# Without an external pin this checks only the mechanics of recovery.
export KERN_FRONT_SHA256=${KERN_FRONT_SHA256:-$(shasum -a 256 < "$tmp/seed" | cut -d' ' -f1)}

cd "$root"
tree="$tmp/clean"
scripts/selfhost-stage.sh "$tree"
cp "$tree"/tests/run/capability_stdlib.{kern,out} "$tree/"
cp "$tree"/tests/ffi/roundtrip.{kern,c,out} "$tree/"

cd "$tree"
if KERN_FRONT_SHA256=invalid scripts/selfhost-rebuild.sh > "$tmp/log" 2>&1; then
    echo 'Accepted an incorrect input compiler digest' >&2
    exit 1
fi
grep -q 'does not match KERN_FRONT_SHA256' "$tmp/log"
scripts/selfhost-rebuild.sh
cp dist/bootstrap/kern-self "$tmp/working"

# A failed rebuild must leave the previous compiler usable.
printf '\nfunc broken(\n' >> selfhost/main.kern
if scripts/selfhost-rebuild.sh > "$tmp/log" 2>&1; then
    echo 'Accepted an incomplete function declaration' >&2
    exit 1
fi
grep -q 'main.kern:' "$tmp/log" || { cat "$tmp/log" >&2; exit 1; }
cmp "$tmp/working" dist/bootstrap/kern-self
# The recovered compiler must build, run and test on its own. No Go
# sources, build wrapper or support files from the original tree.
unset KERN_ROOT
mkdir "$tmp/bin"
cat > "$tmp/bin/go" <<'EOF'
#!/bin/sh
touch "$KERN_GO_INVOKED"
exit 1
EOF
chmod +x "$tmp/bin/go"
export KERN_GO_INVOKED="$tmp/go-invoked" PATH="$tmp/bin:$PATH"
compiler="$tree/dist/bootstrap/kern-self"
"$compiler" check capability_stdlib.kern > "$tmp/response"
grep -Fq '"ok":true,"result":{"files":["capability_stdlib.kern"]}' "$tmp/response"
"$compiler" show-effects examples/selfhost_ir/main.kern > "$tmp/response"
grep -Fq '"name":"demo.main","allocates":false,"traps":true,"spawns":false,"unsafe":false,"label":"proven","trap_kinds":["overflow","conversion"]' "$tmp/response"
"$compiler" build -o "$tmp/app" --opt=release capability_stdlib.kern
"$tmp/app" > "$tmp/output"
cmp capability_stdlib.out "$tmp/output"
"$compiler" run --opt=release --c-source=roundtrip.c roundtrip.kern > "$tmp/output"
cmp roundtrip.out "$tmp/output"
(cd examples/testing && "$compiler" test --human --opt=debug --stack-bytes=8388608) > "$tmp/output"
{
    printf 'PASS %s\n' app.test_product stack.test_push_pop stack.test_push_full stack.test_pop_empty
    echo '4 passed, 0 failed, 0 mismatched, 0 timed out, 0 skipped'
} | cmp - "$tmp/output"
(cd examples/testing && "$compiler" test --human --jobs=2 --run='^stack\.test_push_') > "$tmp/output"
{
    printf 'PASS %s\n' stack.test_push_pop stack.test_push_full
    echo '2 passed, 0 failed, 0 mismatched, 0 timed out, 0 skipped'
} | cmp - "$tmp/output"
(cd examples/testing && "$compiler" test --opt=debug) > "$tmp/response"
grep -Fq '"summary":{"pass":4,"fail":0,"mismatch":0,"timeout":0,"skipped":0}' "$tmp/response"
if [[ -e $KERN_GO_INVOKED ]]; then echo 'Unexpected Go invocation after recovery' >&2; exit 1; fi
echo 'Recovery passed. The compiler checked, built, ran and tested programs after a failed update.'
