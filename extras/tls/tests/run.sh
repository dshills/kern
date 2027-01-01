#!/usr/bin/env bash
# Builds and runs the tests of std/tls: real handshakes and transfers between
# threads over 127.0.0.1, with certificates made for the run. It needs no
# network. See build.sh for the variables it reads; KERN defaults to the
# compiler of this repository, built for the run.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
root=$(cd "$here/../../.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/kern-tls-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

if [ -z "${KERN:-}" ]; then
  (cd "$root" && go build -o "$tmp/kern" ./cmd/kern)
  export KERN=$tmp/kern
fi
mkdir "$tmp/certs"
"$here/certs.sh" "$tmp/certs"
"$here/../build.sh" --flags

for opt in debug release; do
  "$here/../build.sh" --opt="$opt" -o "$tmp/tls_test" "$here/tls_test.kern"
  echo "== $opt"
  # </dev/null: a question on the terminal would be a defect, not a wait
  "$tmp/tls_test" "$tmp/certs" all </dev/null
  # the default store: the test's authority is trusted when it is in it
  SSL_CERT_FILE=$tmp/certs/ca.pem SSL_CERT_DIR=$tmp/none "$tmp/tls_test" "$tmp/certs" system-trusts </dev/null
  SSL_CERT_FILE=$tmp/certs/other.pem SSL_CERT_DIR=$tmp/none "$tmp/tls_test" "$tmp/certs" system-refuses </dev/null
  SSL_CERT_FILE=$tmp/none SSL_CERT_DIR=$tmp/none "$tmp/tls_test" "$tmp/certs" system-refuses </dev/null
done
echo "std/tls: all tests passed"
