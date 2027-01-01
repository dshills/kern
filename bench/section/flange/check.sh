#!/bin/sh
# Runs the tests and the small sweep side by side. KERN names a compiler;
# without it, one is built from this checkout. With FULL=1 the program
# then does its whole sweep and the times.
set -eu
cd "$(dirname "$0")"
parts=../../../examples/web-graphics/technical
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
if [ -z "${KERN:-}" ]; then
    KERN=$out/kern
    (cd ../../.. && go build -o "$KERN" ./cmd/kern)
fi
# One Solids takes 5 MB. Keep enough stack for debug temporaries even
# with older test drivers that ignore the manifest stack limit.
export KERN_STACK_BYTES=67108864
# The parts are the example's own sources. kern.mod cannot name files above
# its directory, so they are given here.
set -- flange.kern audit.kern "$parts/solid.kern" "$parts/parts.kern"
"$KERN" build --opt=release -o "$out/flange" "$@"
"$out/flange" smoke > "$out/smoke.txt" 2>&1 &
smoke=$!
bad=0
"$KERN" test --human flange_test.kern "$@" || bad=1
wait "$smoke" || bad=1
cat "$out/smoke.txt"
if [ "$bad" = 0 ] && [ "${FULL:-}" ]; then "$out/flange" || bad=1; fi
exit "$bad"
