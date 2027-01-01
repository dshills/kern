// The C side of std/tls: a small bridge to OpenSSL's libssl and libcrypto
// (3.0 or later). std/tls.kern declares these functions; docs/tls.md says how
// a program is linked with them. Nothing in an ordinary Kern build uses it.
#ifndef KERN_TLS_H
#define KERN_TLS_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

// A call that returns int64_t gives a count, or one of these, or a negative
// errno value.
#define KERN_TLS_TIMED_OUT (-4294967296LL)   // the deadline passed
#define KERN_TLS_CERTIFICATE (-4294967297LL) // the peer's certificate was refused
#define KERN_TLS_PROTOCOL (-4294967298LL)    // any other TLS failure
#define KERN_TLS_TRUNCATED (-4294967299LL)   // the peer's stream ended without close_notify

// The most plaintext one read or write moves: one TLS record.
#define KERN_TLS_PLAIN 16384

typedef struct kern_tls_ctx kern_tls_ctx;
typedef struct kern_tls_conn kern_tls_conn;

// A context holds the settings many connections share. kern_tls_ctx_new returns
// NULL only without memory. The functions after it return false on failure,
// with a reason in kern_tls_ctx_error; a context with a failure must be freed. A
// finished context is read-only and may be used by several threads.
kern_tls_ctx *kern_tls_ctx_new(bool server);
void kern_tls_ctx_free(kern_tls_ctx *c);
const char *kern_tls_ctx_error(const kern_tls_ctx *c);
bool kern_tls_ctx_trust_default(kern_tls_ctx *c);
bool kern_tls_ctx_trust_pem(kern_tls_ctx *c, const uint8_t *pem, size_t n);
bool kern_tls_ctx_identity(kern_tls_ctx *c, const uint8_t *chain, size_t chain_n, const uint8_t *key, size_t key_n);

// A connection borrows fd, a connected stream socket, which must stay open
// until kern_tls_conn_free. host is the name or the address a client requires of
// the server's certificate. kern_tls_conn_new returns NULL only without memory;
// any other failure is what kern_tls_handshake then returns. One thread at a time
// may use a connection.
kern_tls_conn *kern_tls_conn_new(const kern_tls_ctx *c, int32_t fd, const uint8_t *host, size_t host_n);
// kern_tls_conn_free says goodbye to the peer when it can do so without waiting.
void kern_tls_conn_free(kern_tls_conn *k);
const char *kern_tls_conn_error(const kern_tls_conn *k);
const char *kern_tls_conn_version(const kern_tls_conn *k);
// The buffer of KERN_TLS_PLAIN bytes that kern_tls_read fills and kern_tls_write takes
// its bytes from.
uint8_t *kern_tls_conn_plain(kern_tls_conn *k);
// Encrypted bytes the socket has yet to take: 0 once sending has failed, as it
// will take no more.
size_t kern_tls_conn_unsent(const kern_tls_conn *k);

// Each of these waits at most ns nanoseconds when timed is set.
int64_t kern_tls_handshake(kern_tls_conn *k, uint64_t ns, bool timed);
int64_t kern_tls_read(kern_tls_conn *k, size_t n, uint64_t ns, bool timed);
int64_t kern_tls_write(kern_tls_conn *k, size_t n, uint64_t ns, bool timed);
int64_t kern_tls_flush(kern_tls_conn *k, uint64_t ns, bool timed);
int64_t kern_tls_shutdown(kern_tls_conn *k, uint64_t ns, bool timed);

void kern_tls_wipe(uint8_t *p, size_t n);
size_t kern_tls_text_len(const char *s);

#endif
