#!/usr/bin/env bash
# Makes the certificates of the test in the empty directory $1. They last two
# days, and the keys protect nothing.
set -euo pipefail
cd "$1"
openssl=${OPENSSL:-openssl}
run() { "$openssl" "$@" 2>>openssl.log || { cat openssl.log >&2; exit 1; }; }

cat > ca.cnf <<'CNF'
[req]
distinguished_name = dn
prompt = no
[dn]
CN = replaced by -subj
[authority]
basicConstraints = critical,CA:TRUE
keyUsage = critical,keyCertSign,cRLSign
subjectKeyIdentifier = hash
[ca]
default_ca = test
[test]
dir = .
new_certs_dir = .
database = index.txt
rand_serial = yes
default_md = sha256
policy = any
unique_subject = no
[any]
commonName = supplied
CNF
: > index.txt

key() { run genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$1.key"; }
authority() { # name
  key "$1"
  run req -x509 -new -config ca.cnf -extensions authority -key "$1.key" -subj "/CN=Kern test $1" -days 2 -out "$1.pem"
}
leaf() { # name, issuer, common name, subjectAltName or "", options of openssl ca...
  local name=$1 issuer=$2 cn=$3 san=$4
  shift 4
  key "$name"
  { echo "basicConstraints = critical,CA:FALSE"
    echo "extendedKeyUsage = serverAuth"
    if [ -n "$san" ]; then echo "subjectAltName = $san"; fi; } > "$name.ext"
  run req -new -config ca.cnf -key "$name.key" -subj "/CN=$cn" -out "$name.csr"
  run ca -batch -notext -config ca.cnf -cert "$issuer.pem" -keyfile "$issuer.key" -in "$name.csr" -extfile "$name.ext" "$@" -out "$name.pem"
}

authority ca
authority other
key middle
run req -new -config ca.cnf -key middle.key -subj "/CN=Kern test middle" -out middle.csr
run ca -batch -notext -config ca.cnf -extensions authority -cert ca.pem -keyfile ca.key -in middle.csr -days 2 -out middle.pem

good="DNS:localhost,IP:127.0.0.1"
leaf server ca localhost "$good" -days 2
leaf wrong ca localhost "DNS:example.test,DNS:*.wild.test" -days 2
leaf common ca localhost "" -days 2
leaf expired ca localhost "$good" -startdate 20200101000000Z -enddate 20200102000000Z
leaf chained middle localhost "$good" -days 2
cp chained.pem incomplete.pem
cat middle.pem >> chained.pem
run pkey -in server.key -aes256 -passout pass:secret -out encrypted.key
