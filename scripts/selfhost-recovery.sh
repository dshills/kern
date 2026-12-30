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
unset KERN_ROOT
boot=dist/bootstrap
if KERN_FRONT_SHA256='' scripts/selfhost-rebuild.sh --keep-seed > "$tmp/log" 2>&1; then
    echo 'Kept an unpinned seed' >&2
    exit 1
fi
grep -q 'requires KERN_FRONT and KERN_FRONT_SHA256' "$tmp/log"
if KERN_FRONT_SHA256=invalid scripts/selfhost-rebuild.sh --keep-seed > "$tmp/log" 2>&1; then
    echo 'Accepted an incorrect input compiler digest' >&2
    exit 1
fi
grep -q 'does not match KERN_FRONT_SHA256' "$tmp/log"
cp selfhost/main.kern "$tmp/main.kern"
printf '\nfunc broken(\n' >> selfhost/main.kern
if scripts/selfhost-rebuild.sh --keep-seed > "$tmp/log" 2>&1; then
    echo 'Accepted an incomplete first build' >&2; exit 1
fi
grep -q 'main.kern:' "$tmp/log"
test ! -e "$boot/kern-seed"
test ! -e "$boot/seed.sha256"
test ! -e "$boot/kern-self"
mv "$tmp/main.kern" selfhost/main.kern
scripts/selfhost-rebuild.sh --keep-seed
cmp "$tmp/seed" "$boot/kern-seed"
test "$(cat "$boot/seed.sha256")" = "$KERN_FRONT_SHA256"
if scripts/selfhost-rebuild.sh --keep-seed > "$tmp/log" 2>&1; then
    echo 'Overwrote the existing seed' >&2; exit 1
fi
grep -q 'Refusing to overwrite' "$tmp/log"

# Start over without the external compiler or its original paths.
unset KERN_FRONT KERN_FRONT_SHA256
unlink "$tmp/seed"
cd "$tmp"
mv "$tree" "$tmp/moved project"
tree="$tmp/moved project"
cd "$tree"
mv "$boot/kern-seed" "$boot/kern-front"
if scripts/selfhost-rebuild.sh > "$tmp/log" 2>&1; then
    echo 'Fell back to kern-front with a missing seed' >&2; exit 1
fi
grep -q 'Incomplete seed installation' "$tmp/log"
mv "$boot/kern-front" "$boot/kern-seed"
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
# The moved checkout must work without any files from the original tree.
mkdir "$tmp/bin"
cat > "$tmp/bin/go" <<'EOF'
#!/bin/sh
touch "$KERN_GO_INVOKED"
exit 1
EOF
chmod +x "$tmp/bin/go"
export KERN_GO_INVOKED="$tmp/go-invoked" PATH="$tmp/bin:$tree/$boot:$PATH"
compiler=$(command -v kern)
test "$compiler" = "$tree/$boot/kern"
scripts/selfhost-build.sh -o "$tmp/example" examples/selfhost_ir/main.kern
"$tmp/example" | cmp - <(printf 'sum = 50\n')
(cd examples/testing && printf 'check\ntest\ntest\nrun\nbuild\n' |
    kern dev --stdio --affected --explain -o "$tmp/dev-app") > "$tmp/dev"
test "$(grep -c '"ok":true' "$tmp/dev")" = 5
grep -q '"sequence":3,"action":"test".*"pass":4.*"binary_reused":true' "$tmp/dev"
grep -q '"sequence":5,"action":"build".*"binary_reused":true' "$tmp/dev"
"$tmp/dev-app" | cmp - <(printf '12\n')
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
