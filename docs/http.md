# HTTP (`std/http`)

`std/http` is an HTTP/1.1 client and server in Kern, with no `unsafe` block
and no runtime entry of its own. It reads and writes whole messages within
limits you set, over TCP or any stream that is an `io.Reader` and an
`io.Writer`. It has no TLS, so use it on networks you trust.

## A server and its client

This program is complete. It serves on a port the system picks, makes three
requests of its own and stops.

```kern
module guide
import "std/http"
import "std/io"
import "std/net"
import "std/str"

// answer is called for each request.
func answer(req: view[http.Request]) -> http.Response {
    if req.is_method("POST") {
        return http.Response.with_body(200u32, "text/plain", req.body.as_view())
    }
    if str.equal(req.target.as_view(), "/hello") {
        return http.Response.with_body(200u32, "text/plain", "Hello from Kern")
    }
    return http.Response.new(404u32)
}

// server answers until stopped is set, and returns how many requests it
// answered.
func server(l: own net.TcpListener, stopped: own Shared[Atomic[u32]]) -> u64 {
    match http.serve(l, http.server_options(), || stopped.get().load(Ordering.acquire) != 0u32, |req| answer(req)) {
        Ok(served) => { return served.requests }
        Err(e) => { return 0u64 }
    }
}

func show(r: own Result[http.Response, http.Error]) {
    match r {
        Ok(resp) => {
            print_u64(u64(resp.status))
            print_str(" ")
            print_str(resp.body.as_view())
            println()
        }
        Err(e) => print_str("the request failed\n")
    }
}

func run() -> Result[(), io.IoErr] {
    l := net.TcpListener.bind(net.loopback_v4(0u16))?
    base := Vec[u8].new()
    base.extend("http://")
    base.extend(net.format_addr(l.local_addr()?).as_view())
    hello := base.clone()
    hello.extend("/hello")

    stopped := Shared[Atomic[u32]].new(Atomic[u32].new(0u32))
    match thread.spawn(server, l, stopped.clone()) {
        Ok(running) => {
            show(http.get(hello.as_view(), http.client_options()))
            show(http.get(base.as_view(), http.client_options()))
            show(http.post(base.as_view(), "text/plain", "an echo", http.client_options()))
            stopped.get().store(1u32, Ordering.release)
            print_u64(running.join())
            print_str(" answered\n")
        }
        Err(e) => print_str("no thread\n")
    }
    return Ok(())
}

func main() -> i32 {
    match run() {
        Ok(u) => { return 0i32 }
        Err(e) => { return 1i32 }
    }
}
```

Save it as `guide.kern` and run `kern run guide.kern`:

```text
200 Hello from Kern
404
200 an echo
3 answered
```

The second response is a 404 with an empty body. The same program is a test,
[http_guide.kern](../tests/concurrency/http_guide.kern).

## Making requests

`http.get(url, options)` and `http.post(url, content_type, body, options)`
take an `http:` URL. For another method or more headers, build the request:

```kern
module demo
import "std/http"
import "std/time"

func remove(address: view[]u8) -> Result[u32, http.Error] {
    u := http.parse_url(address)?
    req := u.request("DELETE")?
    req.headers.add("X-Reason", "expired")?
    options := http.client_options()
    options.timeout = time.seconds(5u64)
    resp := http.fetch(u, req, options)?
    return Ok(resp.status)
}
```

- Any status is an `Ok` response. `Err` means there was no complete response.
- `options.timeout` covers connecting, sending and receiving together. It
  does not cover the system's host name lookup.
- Each call uses a connection of its own. To keep one open, make a `Conn`
  and call `exchange` on it.
- Redirects are not followed. Read `Location` and decide.
- A failed request is never sent again, because the server may have acted on
  it.

## Reading headers

`find` gives an index, and `name` and `value` read it. Names compare without
regard to case.

```kern
module demo
import "std/http"

func print_type(r: view[http.Response]) {
    match r.headers.find("content-type") {
        Some(i) => print_str(r.headers.value(i))
        None => print_str("none")
    }
}
```

Repeated headers stay separate: use `count` and `find_from`. `has_token`
searches comma-separated lists such as `Connection`. Headers that follow a
chunked body are in `trailers`, never mixed into `headers`. Do not trust a
trailer for anything a header decides, such as access.

## Serving

`http.serve` handles one connection at a time, so a slow or idle client
delays the others for up to `request_timeout`. To serve several at once,
accept connections in one thread and call `http.serve_stream` in others. The
pool in [http_loopback.kern](../tests/concurrency/http_loopback.kern) does
that with a `sync.Channel`.

| `ServerOptions` | Default | Meaning |
| --- | --- | --- |
| `limits` | `http.limits()` | See below. |
| `request_timeout` | 10 s | For a whole request to arrive, and for an idle connection to be kept. |
| `response_timeout` | 30 s | For the client to take a whole response. |
| `max_requests` | 100 | On one connection. |

The server closes a connection after any malformed request, once it has sent
the matching status. It sends `100 Continue` to a client that waits for it.
A response that cannot be sent as it is, such as a 204 with a body, becomes
a 500. The target is passed on as the client sent it: before you use
it as a file path, percent-decode it, resolve it with `io.canonicalize` and
check that the result is still inside the directory you serve.

## Limits

| `Limits` | Default | Bounds | Server's answer |
| --- | --- | --- | --- |
| `start_line` | 8 KiB | Request or status line, or one chunk-size line | 414 |
| `head` | 32 KiB | Start line and headers; again for chunk extensions and trailers | 431 |
| `headers` | 100 | Header lines; again for trailers | 431 |
| `body` | 1 MiB | Body, after chunked coding is removed | 413 |

A body is held in memory and grows as bytes arrive, so a large
`Content-Length` alone reserves nothing. Crossing a limit is an error. The
result is never a shortened message.

## What is refused

Two programs that disagree about where a message ends can be made to see
different requests. So anything ambiguous is an error:

- both `Transfer-Encoding` and `Content-Length`, or either one twice, even
  with equal values
- a transfer coding other than a single `chunked`, or any in HTTP/1.0
- a length with a sign, a list or anything but digits
- a line that ends in LF alone, a folded header line, or a blank before the
  colon
- a control byte in a header, which also stops a response from being split
- an HTTP/1.1 request without exactly one `Host`
- a stream that ends inside a message (`Truncated`)

One case cannot be detected. A response with neither length nor chunks ends
when the connection does, so a cut connection looks like the end. Its
`framing` is `UntilClose`: check such a body some other way.

## Other streams

`read_request`, `read_response`, `write_request` and `write_response` need
only a reader or a writer. Keep one `Input` for the life of a stream, because
it holds bytes that arrived early. `Conn` does this for you and works over
any type with both interfaces, which is where a TLS stream will fit:

```kern
module demo
import "std/http"
import "std/io"

func ask[S: io.Reader + io.Writer](stream: own S) -> Result[http.Response, http.Error] {
    conn := http.Conn[S].new(stream, http.limits())
    req := http.Request.new("GET", "/")
    req.headers.add("Host", "example.com")?
    return conn.exchange(req, true)
}
```

Two things are then up to the stream:

- **Time.** Report an expired deadline as an error of kind `TimedOut`, as
  `http.TimedTcp` does. A `Conn` over a plain `TcpStream` can wait forever.
- **A true end.** `read` must return 0 only when the peer has ended the
  stream properly. A TLS stream that closes without `close_notify` must
  return an error.

To send a body in pieces, set `framing` to `Chunked`, call
`write_response_head`, then `write_chunk` for each piece and
`write_last_chunk`. Without those calls, a `Chunked` message is sent in
chunks from its `body`.

## Not in this release

TLS, HTTP/2, `CONNECT`, upgrades such as WebSocket, redirects, cookies,
compression, proxies, connection pools and reading a body in pieces. The
server does not add a `Date` header.
