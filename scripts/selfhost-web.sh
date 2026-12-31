# Sourced by the two web qualification scripts when --selfhost is explicit.
# Keep the installed kit intact. Copying its executable to the build directory
# would change where the driver looks for the standard library and runtime.
selfhost_web_setup() {
    local scratch=$1
    KERN=${KERN_FRONT:-"$PWD/dist/bootstrap/kern-self"}
    [[ $KERN == /* ]] || KERN="$PWD/$KERN"
    if [[ ! -x $KERN || ! -f $KERN ]]; then
        echo 'Set KERN_FRONT to the path of a Kern-built compiler.' >&2
        exit 2
    fi
    unset KERN_ROOT
    export KERN KERN_GO_INVOKED="$scratch/go-invoked"
    mkdir "$scratch/no-go"
    cat > "$scratch/no-go/go" <<'SH'
#!/bin/sh
echo 'Unexpected Go invocation during native compiler qualification' >&2
touch "$KERN_GO_INVOKED"
exit 1
SH
    chmod +x "$scratch/no-go/go"
    export PATH="$scratch/no-go:$PATH"
    "$KERN" version | node -e '
        const v = JSON.parse(require("node:fs").readFileSync(0, "utf8"));
        if (!v.ok || v.result.go !== "") {
            console.error("Expected a self-hosted Kern compiler. Check KERN_FRONT.");
            process.exit(1);
        }
        console.log("Testing self-hosted Kern", v.result);
    '
    local file
    for file in tests/negative/wasm_{abi,entry,symbol,unavailable}{,_ok}.kern; do
        [[ -f $file ]] || { echo "Missing Wasm fixture $file" >&2; exit 1; }
    done
    local cases=(tests/negative/wasm_*.kern)
    KERN_FRONT="$KERN" scripts/selfhost-fixtures.sh "${cases[@]}" | tee "$scratch/wasm-checks"
    # Each fixture must run for both pointer widths and optimization levels.
    [[ $(grep -c '^CHECK 4 ' "$scratch/wasm-checks") == ${#cases[@]} ]] || {
        echo 'Incomplete Wasm fixture coverage' >&2
        exit 1
    }
}

selfhost_web_finish() {
    if [[ -e $KERN_GO_INVOKED ]]; then
        echo 'A subprocess attempted to use Go' >&2
        exit 1
    fi
    echo 'Self-hosted web qualification passed with Go blocked.'
}
