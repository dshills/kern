# TLS streams

`std/tls` opens TLS 1.2 and 1.3 connections over `std/net` TCP sockets, as a
client or a server. OpenSSL does the protocol, the cryptography and the
certificate checks. Kern reaches it through a small C bridge in
[extras/tls](../extras/tls/kern_tls.h).

The module is optional. An ordinary Kern build neither compiles the bridge nor
looks for OpenSSL, and only a program that imports `std/tls` needs either.

## Setup

You need clang, `pkg-config` and OpenSSL 3.0 or later with its headers.
LibreSSL and OpenSSL 1.1.1 are refused when the bridge is compiled.

| Host | Command |
| --- | --- |
| macOS | `brew install openssl pkg-config` |
| Ubuntu, Debian | `apt install clang libssl-dev pkg-config` |

After running `scripts/bootstrap.sh`, build from the repository root with
the self-hosted compiler. Add `--sqlite` alongside `--tls` if needed.

```sh
KERN_FRONT="$PWD/dist/bootstrap/kern-front" scripts/selfhost-build.sh -o fetch --tls --release fetch.kern
```

For the Go reference compiler, use the wrapper with `kern build` options.

```sh
extras/tls/build.sh --opt=release -o fetch fetch.kern
```

The script compiles the bridge, then runs `kern build` with a wrapper around
`clang` that adds the bridge and OpenSSL to the final link. `kern build` alone
fails to link such a program, with undefined `kern_tls_` symbols.

| Variable | Meaning |
| --- | --- |
| `KERN` | the `kern` to run, by default the one on `PATH` |
| `CC`, `PKG_CONFIG` | the clang and the `pkg-config` to run |
| `KERN_TLS_CFLAGS`, `KERN_TLS_LIBS` | flags to use in place of `pkg-config`'s |
| `KERN_TLS_EXTRA_FLAGS` | flags added to the compile and the link, such as `-fsanitize=address` |

`extras/tls/build.sh --flags` prints the flags it would use. To link by other
means, compile `extras/tls/kern_tls.c` with the C flags and add the object and
the libraries, normally `-lssl -lcrypto`, to the program's link.

## A client

```kern
module fetch
import "std/io"
import "std/net"
import "std/tls"

func fetch(cfg: view[tls.ClientConfig], at: net.SocketAddr, host: view[]u8) -> Result[Vec[u8], io.IoErr] {
    sock := net.TcpStream.connect(at)?
    match tls.connect(cfg, sock, host) {
        Ok(s) => {
            s.write_all("GET / HTTP/1.0\r\n\r\n")?
            page := Vec[u8].new()
            n := io.read_to_end(s, page)?
            return Ok(page)
        }
        Err(e) => {
            r := io.write_stderr(e.reason.as_view())
            return Err(io.error_of(io.ErrKind.ConnectionAborted))
        }
    }
}
```

Make one `ClientConfig` and share it between connections and threads.

- `ClientConfig.system()` trusts OpenSSL's default store. `SSL_CERT_FILE` and
  `SSL_CERT_DIR` replace it. This is the store of the OpenSSL you linked, not
  the macOS keychain. If it is missing, nothing is trusted and every
  connection fails.
- `ClientConfig.with_ca(pem)` and `with_ca_file(path)` trust only the
  certificates given, and not the default store. Use them for a private
  authority or a test.

A client connects only if the server's certificate leads to a trusted root, is
in date and names the `host` passed to `connect`. A DNS name must be in the
certificate's `subjectAltName`; the older common name is not consulted. An IP
address must be there as an address. No option turns these checks off.

`connect` returns a `TlsErr`. Its `kind` is for the program and its `reason` is
text for a log, for example `the server's certificate was refused: hostname
mismatch`.

## A server

```kern
module greeter
import "std/io"
import "std/net"
import "std/time"
import "std/tls"

func greet(cfg: view[tls.ServerConfig], l: edit[net.TcpListener]) -> Result[(), io.IoErr] {
    sock := l.accept()?
    match tls.accept_timeout(cfg, sock, time.seconds(10u64)) {
        Ok(s) => {
            s.write_all("hello\n")?
            s.shutdown()?
        }
        Err(e) => { }
    }
    return Ok(())
}
```

`ServerConfig.from_files(chain, key)` reads the server's certificate, followed
by any intermediate ones, and its private key. `ServerConfig.new` takes the PEM
texts. An encrypted key is an error; the program never asks for a passphrase.

`accept` waits for as long as the client likes. Use `accept_timeout` on a
network you do not control, and do the handshake on a worker thread so that one
slow client does not hold up the others.

## Reading, writing and closing

A `TlsStream` is an `io.Reader` and an `io.Writer`, so `io.BufReader`,
`io.BufWriter`, `io.read_to_end` and protocol code written for those work over
it. One call moves at most 16,384 bytes.

- **End of stream.** A read returns 0 only when the peer ended the TLS stream.
  If the TCP connection closes first, the read fails with kind
  `ConnectionAborted`, because someone may have cut the data short. Some old
  HTTP servers do close this way.
- **Errors.** Reads and writes return an `io.IoErr`. A TLS failure has kind
  `Other`, and `last_error` has its reason.
- **Closing.** `shutdown` sends everything and ends this side. Destroying the
  stream also ends it, but only if the socket takes the bytes at once. If the
  peer must get every byte, call `shutdown` and then read until 0: a system may
  drop sent data when a socket closes with unread bytes.
- **Timeouts.** `read_timeout` and `write_timeout` wait at most their duration,
  rounded up to a millisecond as in `std/net`, and zero does not wait. After `write_timeout` returns
  `Some(n)`, those `n` bytes belong to the stream: do not write them again.
  `unsent` says how many encrypted bytes still wait, and `flush_timeout` or any
  later call sends them.
- **Polling.** A `net.Poller` can watch a stream. It sees the socket and not
  the bytes the stream has already taken from it. After each report, and after
  the handshake, call `read_timeout` with zero until it returns `None`. Watch
  for writing while `unsent` is not 0.

## Limits

- Hosted native programs on macOS and Linux only. WebAssembly and freestanding
  targets have no sockets. The interpreter cannot call C, so `kern run` and the
  interpreted half of `kern test` trap at the first call of the module; `kern
  check` works.
- `build.sh` builds for the host. For another target, compile the bridge and
  supply OpenSSL for that target yourself.
- Client certificates, ALPN (and so HTTP/2), certificate revocation checks,
  session resumption settings and the choice of ciphers are not offered. The
  rest is OpenSSL's default, including its configuration file.
- The only transport is `net.TcpStream`.
- Kern has no way to pass C the address of a slice, so each read and write
  copies its bytes once through a buffer of the bridge. Private key text is
  wiped from the bridge's copies, but not from a `Vec` you read it into.

## Tests

```sh
extras/tls/tests/run.sh
```

It makes certificates in a temporary directory with the `openssl` command and
needs no network. Client and server threads shake hands over 127.0.0.1 and move
a megabyte each way. Other cases check that a client refuses an unknown
authority, another name or address, an expired certificate and an incomplete
chain, and that cut streams, silent peers and full sockets behave as above. The
script runs debug and release builds.
