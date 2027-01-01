// See kern_tls.h and docs/tls.md.
//
// OpenSSL never touches the socket. It reads and writes two memory BIOs, and
// this file moves their bytes to and from the descriptor with calls that do
// not wait, polling between them. So a deadline holds whatever mode the
// descriptor is in, a write to a closed connection is an error and not a
// SIGPIPE, and SSL_write always completes: a caller that gives up on a slow
// peer has no half-made write it must repeat with the same bytes.
#if defined(__linux__) && !defined(_GNU_SOURCE)
#define _GNU_SOURCE // clock_gettime and MSG_DONTWAIT under -std=c11
#endif
#include "kern_tls.h"

#include <errno.h>
#include <limits.h>
#include <poll.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <time.h>

#include <openssl/bio.h>
#include <openssl/crypto.h>
#include <openssl/err.h>
#include <openssl/pem.h>
#include <openssl/ssl.h>
#include <openssl/x509.h>
#include <openssl/x509_vfy.h>
#include <openssl/x509v3.h>

#if OPENSSL_VERSION_NUMBER < 0x30000000L || defined(LIBRESSL_VERSION_NUMBER)
#error "std/tls needs OpenSSL 3.0 or later"
#endif

#ifdef MSG_NOSIGNAL
#define SEND_FLAGS (MSG_DONTWAIT | MSG_NOSIGNAL)
#else
#define SEND_FLAGS MSG_DONTWAIT // std/net sets SO_NOSIGPIPE on its sockets
#endif

// A read stops taking in more while this much output is waiting, so a peer
// that provokes replies and never reads them cannot make the queue grow.
#define OUT_LIMIT 65536

struct kern_tls_ctx {
    SSL_CTX *ssl;
    bool server;
    bool ok;
    char err[256];
};

struct kern_tls_conn {
    SSL *ssl;
    BIO *in, *out; // owned by ssl
    int fd;
    bool server;
    bool open;      // the handshake is done
    bool closed;    // this side has sent close_notify
    bool eof;       // the socket has no more to read
    int64_t failed; // the failure that ended the connection, or 0
    int out_errno;  // why the socket stopped taking bytes, or 0
    size_t at, end; // staged[at:end] has left `out` but not been sent
    char err[256];
    uint8_t plain[KERN_TLS_PLAIN];
    uint8_t staged[KERN_TLS_PLAIN];
    uint8_t taken[KERN_TLS_PLAIN];
};

static void set_text(char *err, const char *s) { snprintf(err, 256, "%s", s); }

// take_error describes the oldest error OpenSSL queued, and empties the queue.
static void take_error(char *err, const char *what) {
    unsigned long e = ERR_get_error();
    const char *why = e != 0 ? ERR_reason_error_string(e) : NULL;
    if (why != NULL) {
        snprintf(err, 256, "%s: %s", what, why);
    } else {
        set_text(err, what);
    }
    ERR_clear_error();
}

// ---- contexts ----

static bool ctx_fail(kern_tls_ctx *c, const char *what) {
    c->ok = false;
    take_error(c->err, what);
    return false;
}

// The library's default would ask for a passphrase on the terminal.
static int no_passphrase(char *buf, int size, int rwflag, void *u) {
    (void)buf, (void)size, (void)rwflag, (void)u;
    return -1;
}

kern_tls_ctx *kern_tls_ctx_new(bool server) {
    kern_tls_ctx *c = OPENSSL_zalloc(sizeof *c);
    if (c == NULL) return NULL;
    ERR_clear_error();
    c->server = server;
    c->ok = true;
    c->ssl = SSL_CTX_new(server ? TLS_server_method() : TLS_client_method());
    if (c->ssl == NULL) {
        ctx_fail(c, "cannot make a TLS context");
        return c;
    }
    if (SSL_CTX_set_min_proto_version(c->ssl, TLS1_2_VERSION) != 1) ctx_fail(c, "cannot require TLS 1.2");
    SSL_CTX_set_options(c->ssl, SSL_OP_NO_RENEGOTIATION);
    SSL_CTX_set_verify(c->ssl, server ? SSL_VERIFY_NONE : SSL_VERIFY_PEER, NULL);
    return c;
}

void kern_tls_ctx_free(kern_tls_ctx *c) {
    if (c == NULL) return;
    SSL_CTX_free(c->ssl);
    OPENSSL_free(c);
}

const char *kern_tls_ctx_error(const kern_tls_ctx *c) { return c == NULL ? "out of memory" : c->err; }

bool kern_tls_ctx_trust_default(kern_tls_ctx *c) {
    if (c == NULL || !c->ok) return false;
    ERR_clear_error();
    if (SSL_CTX_set_default_verify_paths(c->ssl) != 1) return ctx_fail(c, "cannot load the default trust store");
    ERR_clear_error(); // a store that is missing is not an error: it trusts nobody
    return true;
}

static BIO *pem_reader(const uint8_t *p, size_t n) { return n > INT_MAX ? NULL : BIO_new_mem_buf(p, (int)n); }

// at_end says whether a PEM read failed only because nothing was left.
static bool at_end(void) {
    unsigned long e = ERR_peek_last_error();
    if (ERR_GET_LIB(e) != ERR_LIB_PEM || ERR_GET_REASON(e) != PEM_R_NO_START_LINE) return false;
    ERR_clear_error();
    return true;
}

bool kern_tls_ctx_trust_pem(kern_tls_ctx *c, const uint8_t *pem, size_t n) {
    if (c == NULL || !c->ok) return false;
    ERR_clear_error();
    BIO *b = pem_reader(pem, n);
    if (b == NULL) return ctx_fail(c, "cannot read the CA certificates");
    X509_STORE *store = SSL_CTX_get_cert_store(c->ssl);
    size_t count = 0;
    bool ok = true;
    X509 *x;
    while (ok && (x = PEM_read_bio_X509(b, NULL, no_passphrase, NULL)) != NULL) {
        ok = X509_STORE_add_cert(store, x) == 1;
        X509_free(x);
        count++;
    }
    BIO_free(b);
    if (!ok || !at_end()) return ctx_fail(c, "cannot read the CA certificates");
    if (count == 0) return ctx_fail(c, "no CA certificate in the PEM text");
    return true;
}

bool kern_tls_ctx_identity(kern_tls_ctx *c, const uint8_t *chain, size_t chain_n, const uint8_t *key, size_t key_n) {
    if (c == NULL || !c->ok) return false;
    ERR_clear_error();
    BIO *b = pem_reader(chain, chain_n);
    X509 *x = b == NULL ? NULL : PEM_read_bio_X509(b, NULL, no_passphrase, NULL);
    bool ok = x != NULL && SSL_CTX_use_certificate(c->ssl, x) == 1;
    X509_free(x);
    while (ok && (x = PEM_read_bio_X509(b, NULL, no_passphrase, NULL)) != NULL) {
        ok = SSL_CTX_add0_chain_cert(c->ssl, x) == 1;
        if (!ok) X509_free(x);
    }
    BIO_free(b);
    if (!ok || !at_end()) return ctx_fail(c, "cannot read the server's certificate chain");

    b = pem_reader(key, key_n);
    EVP_PKEY *k = b == NULL ? NULL : PEM_read_bio_PrivateKey(b, NULL, no_passphrase, NULL);
    BIO_free(b);
    if (k == NULL) return ctx_fail(c, "cannot read the server's private key (an encrypted key is not supported)");
    ok = SSL_CTX_use_PrivateKey(c->ssl, k) == 1 && SSL_CTX_check_private_key(c->ssl) == 1;
    EVP_PKEY_free(k);
    if (!ok) return ctx_fail(c, "the private key does not fit the certificate");
    return true;
}

// ---- connections ----

static int64_t conn_fail(kern_tls_conn *k, int64_t code, const char *what) {
    k->failed = code;
    take_error(k->err, what);
    return code;
}

// require_host makes the handshake accept only a certificate for host.
static bool require_host(kern_tls_conn *k, const uint8_t *host, size_t n) {
    char name[256];
    if (n > 1 && host[n - 1] == '.') n--; // a fully qualified name's final dot is in no certificate
    // a name with a leading dot would match every subdomain
    if (n == 0 || n >= sizeof name || host[0] == '.' || memchr(host, 0, n) != NULL) {
        conn_fail(k, -EINVAL, "the server's name is not a host name or an IP address");
        return false;
    }
    memcpy(name, host, n);
    name[n] = 0;
    X509_VERIFY_PARAM *want = SSL_get0_param(k->ssl);
    X509_VERIFY_PARAM_set_hostflags(want, X509_CHECK_FLAG_NO_PARTIAL_WILDCARDS | X509_CHECK_FLAG_NEVER_CHECK_SUBJECT);
    bool ok;
    ASN1_OCTET_STRING *ip = a2i_IPADDRESS(name);
    if (ip != NULL) { // an address is never sent as a server name (RFC 6066)
        ASN1_OCTET_STRING_free(ip);
        ok = X509_VERIFY_PARAM_set1_ip_asc(want, name) == 1;
    } else {
        ERR_clear_error();
        ok = X509_VERIFY_PARAM_set1_host(want, name, n) == 1 && SSL_set_tlsext_host_name(k->ssl, name) == 1;
    }
    if (!ok) conn_fail(k, KERN_TLS_PROTOCOL, "cannot require the server's name");
    return ok;
}

kern_tls_conn *kern_tls_conn_new(const kern_tls_ctx *c, int32_t fd, const uint8_t *host, size_t host_n) {
    kern_tls_conn *k = OPENSSL_zalloc(sizeof *k);
    if (k == NULL) return NULL;
    ERR_clear_error();
    k->fd = fd;
    if (c == NULL || !c->ok) {
        conn_fail(k, -EINVAL, "the TLS settings are not usable");
        return k;
    }
    k->server = c->server;
    k->ssl = SSL_new(c->ssl);
    BIO *in = BIO_new(BIO_s_mem()), *out = BIO_new(BIO_s_mem());
    if (k->ssl == NULL || in == NULL || out == NULL) {
        BIO_free(in);
        BIO_free(out);
        conn_fail(k, KERN_TLS_PROTOCOL, "cannot make a TLS connection");
        return k;
    }
    BIO_set_mem_eof_return(in, -1); // empty means "not yet", until the socket ends
    SSL_set_bio(k->ssl, in, out);
    k->in = in;
    k->out = out;
    if (k->server) {
        SSL_set_accept_state(k->ssl);
    } else {
        SSL_set_connect_state(k->ssl);
        require_host(k, host, host_n);
    }
    return k;
}

const char *kern_tls_conn_error(const kern_tls_conn *k) { return k == NULL ? "out of memory" : k->err; }
const char *kern_tls_conn_version(const kern_tls_conn *k) { return k == NULL || !k->open ? "" : SSL_get_version(k->ssl); }
uint8_t *kern_tls_conn_plain(kern_tls_conn *k) { return k->plain; }

size_t kern_tls_conn_unsent(const kern_tls_conn *k) {
    return k == NULL || k->out == NULL || k->out_errno != 0 ? 0 : k->end - k->at + BIO_ctrl_pending(k->out);
}

// ---- the socket ----

static uint64_t now_ns(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (uint64_t)t.tv_sec * 1000000000u + (uint64_t)t.tv_nsec;
}

typedef struct {
    bool timed;
    uint64_t start, ns;
} limit;

static limit limit_of(uint64_t ns, bool timed) { return (limit){timed, timed ? now_ns() : 0, ns}; }

// wait_for returns 1 when the socket is ready, 0 when the time has passed.
static int64_t wait_for(kern_tls_conn *k, short events, const limit *l) {
    for (;;) {
        int ms = -1;
        if (l->timed) {
            uint64_t spent = now_ns() - l->start;
            if (spent >= l->ns) return 0;
            uint64_t left = l->ns - spent;
            uint64_t whole = left / 1000000u + (left % 1000000u != 0);
            ms = whole > INT_MAX ? INT_MAX : (int)whole;
        }
        struct pollfd p = {k->fd, events, 0};
        int r = poll(&p, 1, ms);
        if (r > 0) return 1;
        if (r < 0 && errno != EINTR) return -errno;
    }
}

// send_some sends queued output until the socket would block: 1 when none is
// left, 0 when some is, or -errno, after which nothing more can be sent.
static int64_t send_some(kern_tls_conn *k) {
    if (k->out_errno != 0) return -k->out_errno;
    for (;;) {
        if (k->at == k->end) {
            int n = BIO_read(k->out, k->staged, sizeof k->staged);
            if (n <= 0) return 1;
            k->at = 0;
            k->end = (size_t)n;
        }
        ssize_t n = send(k->fd, k->staged + k->at, k->end - k->at, SEND_FLAGS);
        if (n >= 0) {
            k->at += (size_t)n;
        } else if (errno == EAGAIN || errno == EWOULDBLOCK) {
            return 0;
        } else if (errno != EINTR) {
            k->out_errno = errno;
            return -k->out_errno;
        }
    }
}

// send_all waits until all queued output is sent: 1, 0 when time ran out, or -errno.
static int64_t send_all(kern_tls_conn *k, const limit *l) {
    for (;;) {
        int64_t r = send_some(k);
        if (r != 0) return r;
        r = wait_for(k, POLLOUT, l);
        if (r <= 0) return r;
    }
}

// receive_some gives OpenSSL what the socket has: 1 when there was something
// (or the end), 0 when the socket would block, or -errno.
static int64_t receive_some(kern_tls_conn *k) {
    for (;;) {
        ssize_t n = recv(k->fd, k->taken, sizeof k->taken, MSG_DONTWAIT);
        if (n > 0) return BIO_write(k->in, k->taken, (int)n) == (int)n ? 1 : -ENOMEM;
        if (n == 0) {
            k->eof = true;
            BIO_set_mem_eof_return(k->in, 0);
            return 1;
        }
        if (errno == EAGAIN || errno == EWOULDBLOCK) return 0;
        if (errno != EINTR) return -errno;
    }
}

// more_input is called when OpenSSL needs bytes to go on: it sends what is
// queued and receives something, and returns 1 to try again, 0 when time ran
// out, or -errno. A failure to send is kept for the next write: what the peer
// said before it went away can still be read.
static int64_t more_input(kern_tls_conn *k, const limit *l) {
    for (;;) {
        (void)send_some(k);
        size_t unsent = kern_tls_conn_unsent(k);
        bool full = unsent > OUT_LIMIT;
        if (!full) {
            int64_t r = receive_some(k);
            if (r != 0) return r;
        }
        int64_t r = wait_for(k, (short)((full ? 0 : POLLIN) | (unsent > 0 ? POLLOUT : 0)), l);
        if (r <= 0) return r;
    }
}

// ssl_fail records why OpenSSL ended the connection and sends its alert, if
// that needs no waiting.
static int64_t ssl_fail(kern_tls_conn *k, const char *what) {
    unsigned long e = ERR_peek_error();
    long verdict = SSL_get_verify_result(k->ssl);
    if (!k->open && !k->server && verdict != X509_V_OK) {
        char text[200];
        snprintf(text, sizeof text, "the server's certificate was refused: %s", X509_verify_cert_error_string(verdict));
        ERR_clear_error();
        conn_fail(k, KERN_TLS_CERTIFICATE, text);
    } else if (k->eof && (e == 0 || ERR_GET_REASON(e) == SSL_R_UNEXPECTED_EOF_WHILE_READING)) {
        ERR_clear_error();
        conn_fail(k, KERN_TLS_TRUNCATED, "the peer closed the connection without ending the TLS stream");
    } else {
        conn_fail(k, KERN_TLS_PROTOCOL, what);
    }
    (void)send_some(k);
    return k->failed;
}

static int64_t socket_fail(kern_tls_conn *k, int64_t code) {
    ERR_clear_error();
    return conn_fail(k, code, "the connection failed");
}

// usable is 0, or the failure of a call on a connection that is not open.
static int64_t usable(kern_tls_conn *k) {
    if (k == NULL) return -ENOMEM;
    if (k->failed != 0) return k->failed;
    return k->open ? 0 : -ENOTCONN;
}

int64_t kern_tls_handshake(kern_tls_conn *k, uint64_t ns, bool timed) {
    if (k == NULL) return -ENOMEM;
    if (k->failed != 0) return k->failed;
    if (k->open) return 0;
    limit l = limit_of(ns, timed);
    for (;;) {
        ERR_clear_error();
        int r = SSL_do_handshake(k->ssl);
        if (r == 1) break;
        if (SSL_get_error(k->ssl, r) != SSL_ERROR_WANT_READ) return ssl_fail(k, "the TLS handshake failed");
        int64_t m = more_input(k, &l);
        if (m == 0) return conn_fail(k, KERN_TLS_TIMED_OUT, "the TLS handshake took too long");
        if (m < 0) return socket_fail(k, m);
    }
    // SSL_VERIFY_PEER has already ended the handshake of a client whose
    // server is not verified; no later change to the settings may undo that.
    if (!k->server && (SSL_get0_peer_certificate(k->ssl) == NULL || SSL_get_verify_result(k->ssl) != X509_V_OK)) {
        return conn_fail(k, KERN_TLS_CERTIFICATE, "the server's certificate was not verified");
    }
    int64_t s = send_all(k, &l);
    if (s == 0) return conn_fail(k, KERN_TLS_TIMED_OUT, "the TLS handshake took too long");
    if (s < 0) return socket_fail(k, s);
    k->open = true;
    return 0;
}

int64_t kern_tls_read(kern_tls_conn *k, size_t n, uint64_t ns, bool timed) {
    int64_t bad = usable(k);
    if (bad != 0) return bad;
    if (n == 0) return 0;
    if (n > sizeof k->plain) n = sizeof k->plain;
    limit l = limit_of(ns, timed);
    for (;;) {
        ERR_clear_error();
        int r = SSL_read(k->ssl, k->plain, (int)n);
        if (r > 0) return r;
        int e = SSL_get_error(k->ssl, r);
        if (e == SSL_ERROR_ZERO_RETURN) return 0;
        if (e != SSL_ERROR_WANT_READ) return ssl_fail(k, "the TLS stream failed");
        int64_t m = more_input(k, &l);
        if (m == 0) return KERN_TLS_TIMED_OUT;
        if (m < 0) return socket_fail(k, m);
    }
}

int64_t kern_tls_write(kern_tls_conn *k, size_t n, uint64_t ns, bool timed) {
    int64_t bad = usable(k);
    if (bad != 0) return bad;
    if (k->closed) return -EPIPE;
    if (n == 0) return 0;
    if (n > sizeof k->plain) n = sizeof k->plain;
    limit l = limit_of(ns, timed);
    // what an earlier write left goes first, so at most one record waits here
    int64_t s = send_all(k, &l);
    if (s == 0) return KERN_TLS_TIMED_OUT;
    if (s < 0) return s;
    ERR_clear_error();
    int r = SSL_write(k->ssl, k->plain, (int)n);
    if (r <= 0) return ssl_fail(k, "the TLS stream failed");
    // OpenSSL has the bytes: a deadline that passes now leaves them queued
    s = send_all(k, &l);
    return s < 0 ? s : r;
}

int64_t kern_tls_flush(kern_tls_conn *k, uint64_t ns, bool timed) {
    int64_t bad = usable(k);
    if (bad != 0) return bad;
    limit l = limit_of(ns, timed);
    int64_t s = send_all(k, &l);
    return s == 0 ? KERN_TLS_TIMED_OUT : s < 0 ? s : 0;
}

int64_t kern_tls_shutdown(kern_tls_conn *k, uint64_t ns, bool timed) {
    int64_t bad = usable(k);
    if (bad != 0) return bad;
    if (!k->closed) {
        ERR_clear_error();
        if (SSL_shutdown(k->ssl) < 0) return ssl_fail(k, "cannot end the TLS stream");
        k->closed = true;
    }
    return kern_tls_flush(k, ns, timed);
}

void kern_tls_conn_free(kern_tls_conn *k) {
    if (k == NULL) return;
    if (k->open && k->failed == 0) (void)kern_tls_shutdown(k, 0, true);
    SSL_free(k->ssl);
    ERR_clear_error();
    OPENSSL_clear_free(k, sizeof *k);
}

void kern_tls_wipe(uint8_t *p, size_t n) { OPENSSL_cleanse(p, n); }
size_t kern_tls_text_len(const char *s) { return strlen(s); }
