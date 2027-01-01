/*
 * Opt-in C bridge for Kern's std/sqlite module over system libsqlite3.
 *
 * Responsibilities:
 *   - Safe C-string / length-delimited byte conversions (preserving empty
 *     strings/blobs vs NULL and rejecting embedded NULs in paths/SQL/names).
 *   - Portable SQLITE_TRANSIENT bindings for text and blob parameters.
 *   - Atomic reference-counted database handles so prepared statements never
 *     dangle or operate on a zombie sqlite3* handle if a Conn is dropped or
 *     closed before its statements.
 *   - Immediate error message capture (including sqlite3_exec's heap-allocated
 *     errmsg, which is always freed with sqlite3_free).
 */

#include <limits.h>
#include <stdatomic.h>
#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#include <sqlite3.h>

typedef struct kern_sqlite_db {
    sqlite3 *db;
    _Atomic size_t refs;
    _Atomic size_t stmts;
    int32_t err_code;
    int32_t err_ext;
    char *err_msg;
    size_t err_msg_len;
} kern_sqlite_db;

typedef struct kern_sqlite_stmt {
    kern_sqlite_db *owner;
    sqlite3_stmt *stmt;
    const uint8_t *buf_ptr;
    size_t buf_len;
} kern_sqlite_stmt;

static void write_out_error(
    int32_t code,
    int32_t ext,
    const char *msg,
    int32_t *out_codes,
    uint8_t *out_msg,
    size_t out_msg_cap,
    size_t *out_msg_len
) {
    if (out_codes != NULL) {
        out_codes[0] = code;
        out_codes[1] = ext;
    }
    if (msg == NULL) {
        msg = sqlite3_errstr(code);
        if (msg == NULL) {
            msg = "sqlite error";
        }
    }
    size_t n = strlen(msg);
    if (out_msg != NULL && out_msg_cap > 0) {
        size_t copy_n = n < out_msg_cap ? n : out_msg_cap;
        if (copy_n > 0) {
            memcpy(out_msg, msg, copy_n);
        }
        if (out_msg_len != NULL) {
            *out_msg_len = copy_n;
        }
    } else if (out_msg_len != NULL) {
        *out_msg_len = 0;
    }
}

static void db_clear_err(kern_sqlite_db *h) {
    if (h == NULL) {
        return;
    }
    free(h->err_msg);
    h->err_msg = NULL;
    h->err_msg_len = 0;
    h->err_code = SQLITE_OK;
    h->err_ext = SQLITE_OK;
}

static void db_set_msg(kern_sqlite_db *h, int32_t code, int32_t ext, const char *msg) {
    if (h == NULL) {
        return;
    }
    db_clear_err(h);
    h->err_code = code;
    h->err_ext = ext;
    if (msg == NULL) {
        msg = sqlite3_errstr(code);
        if (msg == NULL) {
            msg = "sqlite error";
        }
    }
    size_t n = strlen(msg);
    char *copy = (char *)malloc(n + 1);
    if (copy != NULL) {
        memcpy(copy, msg, n);
        copy[n] = '\0';
        h->err_msg = copy;
        h->err_msg_len = n;
    }
}

static void db_capture_err(kern_sqlite_db *h, int32_t fallback_rc) {
    if (h == NULL) {
        return;
    }
    int32_t code = fallback_rc & 0xFF;
    int32_t ext = fallback_rc;
    const char *msg = NULL;
    if (h->db != NULL) {
        int32_t db_code = sqlite3_errcode(h->db);
        int32_t db_ext = sqlite3_extended_errcode(h->db);
        if (db_code != SQLITE_OK || code == SQLITE_OK) {
            code = db_code;
            ext = db_ext;
            msg = sqlite3_errmsg(h->db);
        }
    }
    db_set_msg(h, code, ext, msg);
}

static void db_release_ref(kern_sqlite_db *h) {
    if (h == NULL) {
        return;
    }
    if (atomic_fetch_sub_explicit(&h->refs, 1, memory_order_acq_rel) == 1) {
        if (h->db != NULL) {
            (void)sqlite3_close_v2(h->db);
            h->db = NULL;
        }
        db_clear_err(h);
        free(h);
    }
}

static int has_embedded_nul(const uint8_t *p, size_t n) {
    if (n == 0) {
        return 0;
    }
    if (p == NULL) {
        return 1;
    }
    return memchr(p, 0, n) != NULL;
}

static char *dup_cstr(const uint8_t *p, size_t n) {
    char *s = (char *)malloc(n + 1);
    if (s == NULL) {
        return NULL;
    }
    if (n > 0 && p != NULL) {
        memcpy(s, p, n);
    }
    s[n] = '\0';
    return s;
}

/* --- Version info --- */

int32_t kern_sqlite_libversion_number(void) {
    return (int32_t)sqlite3_libversion_number();
}

const uint8_t *kern_sqlite_libversion_ptr(void) {
    return (const uint8_t *)sqlite3_libversion();
}

size_t kern_sqlite_libversion_len(void) {
    const char *v = sqlite3_libversion();
    return v != NULL ? strlen(v) : 0;
}

/* --- Open / Close / Drop --- */

static int map_open_flags(int32_t bits) {
    int flags = 0;
    if ((bits & 1) != 0) {
        flags |= SQLITE_OPEN_READONLY;
    } else {
        flags |= SQLITE_OPEN_READWRITE;
        if ((bits & 2) != 0) {
            flags |= SQLITE_OPEN_CREATE;
        }
    }
#ifdef SQLITE_OPEN_URI
    if ((bits & 4) != 0) {
        flags |= SQLITE_OPEN_URI;
    }
#endif
#ifdef SQLITE_OPEN_MEMORY
    if ((bits & 8) != 0) {
        flags |= SQLITE_OPEN_MEMORY;
    }
#endif
#ifdef SQLITE_OPEN_NOMUTEX
    if ((bits & 16) != 0) {
        flags |= SQLITE_OPEN_NOMUTEX;
    }
#endif
#ifdef SQLITE_OPEN_FULLMUTEX
    if ((bits & 32) != 0) {
        flags |= SQLITE_OPEN_FULLMUTEX;
    }
#endif
    return flags;
}

kern_sqlite_db *kern_sqlite_open(
    const uint8_t *path,
    size_t path_len,
    int32_t flags,
    int32_t *out_codes,
    uint8_t *out_msg,
    size_t out_msg_cap,
    size_t *out_msg_len
) {
    if (has_embedded_nul(path, path_len)) {
        write_out_error(
            SQLITE_MISUSE,
            SQLITE_MISUSE,
            "database path contains NUL byte",
            out_codes,
            out_msg,
            out_msg_cap,
            out_msg_len
        );
        return NULL;
    }

    char *cpath = dup_cstr(path, path_len);
    if (cpath == NULL) {
        write_out_error(
            SQLITE_NOMEM,
            SQLITE_NOMEM,
            "out of memory allocating database path",
            out_codes,
            out_msg,
            out_msg_cap,
            out_msg_len
        );
        return NULL;
    }

    sqlite3 *raw = NULL;
    int rc = sqlite3_open_v2(cpath, &raw, map_open_flags(flags), NULL);
    free(cpath);

    if (rc != SQLITE_OK) {
        int32_t code = rc & 0xFF;
        int32_t ext = rc;
        const char *msg = NULL;
        if (raw != NULL) {
            code = sqlite3_errcode(raw);
            ext = sqlite3_extended_errcode(raw);
            msg = sqlite3_errmsg(raw);
        }
        write_out_error(code, ext, msg, out_codes, out_msg, out_msg_cap, out_msg_len);
        if (raw != NULL) {
            (void)sqlite3_close_v2(raw);
        }
        return NULL;
    }

    kern_sqlite_db *h = (kern_sqlite_db *)calloc(1, sizeof(kern_sqlite_db));
    if (h == NULL) {
        (void)sqlite3_close_v2(raw);
        write_out_error(
            SQLITE_NOMEM,
            SQLITE_NOMEM,
            "out of memory allocating database handle",
            out_codes,
            out_msg,
            out_msg_cap,
            out_msg_len
        );
        return NULL;
    }

    h->db = raw;
    atomic_init(&h->refs, 1);
    atomic_init(&h->stmts, 0);
    return h;
}

int32_t kern_sqlite_close(
    kern_sqlite_db *h,
    int32_t *out_codes,
    uint8_t *out_msg,
    size_t out_msg_cap,
    size_t *out_msg_len
) {
    if (h == NULL) {
        return SQLITE_OK;
    }

    size_t live = atomic_load_explicit(&h->stmts, memory_order_acquire);
    if (live > 0) {
        write_out_error(
            SQLITE_BUSY,
            SQLITE_BUSY,
            "unable to close due to unfinalized statements",
            out_codes,
            out_msg,
            out_msg_cap,
            out_msg_len
        );
        /*
         * Drop the Conn's reference while leaving sqlite3* open until the last
         * live Stmt is finalized/dropped.
         */
        db_release_ref(h);
        return SQLITE_BUSY;
    }

    int rc = SQLITE_OK;
    if (h->db != NULL) {
        rc = sqlite3_close(h->db);
        if (rc == SQLITE_OK) {
            h->db = NULL;
        } else {
            int32_t code = sqlite3_errcode(h->db);
            int32_t ext = sqlite3_extended_errcode(h->db);
            const char *msg = sqlite3_errmsg(h->db);
            write_out_error(code, ext, msg, out_codes, out_msg, out_msg_cap, out_msg_len);
            /* Ensure the handle is never leaked even if close failed. */
            (void)sqlite3_close_v2(h->db);
            h->db = NULL;
        }
    }
    db_release_ref(h);
    return (int32_t)(rc & 0xFF);
}

void kern_sqlite_drop_db(kern_sqlite_db *h) {
    db_release_ref(h);
}

/* --- Connection helpers --- */

int32_t kern_sqlite_exec(kern_sqlite_db *h, const uint8_t *sql, size_t sql_len) {
    if (h == NULL || h->db == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(h);
    if (has_embedded_nul(sql, sql_len)) {
        db_set_msg(h, SQLITE_MISUSE, SQLITE_MISUSE, "SQL string contains NUL byte");
        return SQLITE_MISUSE;
    }
    char *csql = dup_cstr(sql, sql_len);
    if (csql == NULL) {
        db_set_msg(h, SQLITE_NOMEM, SQLITE_NOMEM, "out of memory allocating SQL buffer");
        return SQLITE_NOMEM;
    }
    char *errmsg = NULL;
    int rc = sqlite3_exec(h->db, csql, NULL, NULL, &errmsg);
    free(csql);
    if (rc != SQLITE_OK) {
        int32_t code = sqlite3_errcode(h->db);
        int32_t ext = sqlite3_extended_errcode(h->db);
        if (code == SQLITE_OK) {
            code = rc & 0xFF;
            ext = rc;
        }
        const char *msg = errmsg != NULL ? errmsg : sqlite3_errmsg(h->db);
        db_set_msg(h, code, ext, msg);
        if (errmsg != NULL) {
            sqlite3_free(errmsg);
        }
        return code;
    }
    if (errmsg != NULL) {
        sqlite3_free(errmsg);
    }
    return SQLITE_OK;
}

int32_t kern_sqlite_busy_timeout(kern_sqlite_db *h, int32_t ms) {
    if (h == NULL || h->db == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(h);
    int rc = sqlite3_busy_timeout(h->db, (int)ms);
    if (rc != SQLITE_OK) {
        db_capture_err(h, rc);
        return (int32_t)(rc & 0xFF);
    }
    return SQLITE_OK;
}

int64_t kern_sqlite_changes(kern_sqlite_db *h) {
    if (h == NULL || h->db == NULL) {
        return 0;
    }
#if SQLITE_VERSION_NUMBER >= 3037000
    return (int64_t)sqlite3_changes64(h->db);
#else
    return (int64_t)sqlite3_changes(h->db);
#endif
}

int64_t kern_sqlite_total_changes(kern_sqlite_db *h) {
    if (h == NULL || h->db == NULL) {
        return 0;
    }
#if SQLITE_VERSION_NUMBER >= 3037000
    return (int64_t)sqlite3_total_changes64(h->db);
#else
    return (int64_t)sqlite3_total_changes(h->db);
#endif
}

int64_t kern_sqlite_last_insert_rowid(kern_sqlite_db *h) {
    if (h == NULL || h->db == NULL) {
        return 0;
    }
    return (int64_t)sqlite3_last_insert_rowid(h->db);
}

int32_t kern_sqlite_get_autocommit(kern_sqlite_db *h) {
    if (h == NULL || h->db == NULL) {
        return 1;
    }
    return (int32_t)sqlite3_get_autocommit(h->db);
}

/* --- Error accessors on db --- */

int32_t kern_sqlite_err_code(const kern_sqlite_db *h) {
    if (h == NULL) {
        return SQLITE_MISUSE;
    }
    return h->err_code;
}

int32_t kern_sqlite_err_extended(const kern_sqlite_db *h) {
    if (h == NULL) {
        return SQLITE_MISUSE;
    }
    return h->err_ext;
}

const uint8_t *kern_sqlite_err_msg_ptr(const kern_sqlite_db *h) {
    if (h == NULL) {
        return NULL;
    }
    return (const uint8_t *)h->err_msg;
}

size_t kern_sqlite_err_msg_len(const kern_sqlite_db *h) {
    if (h == NULL) {
        return 0;
    }
    return h->err_msg_len;
}

/* --- Prepared statements --- */

kern_sqlite_stmt *kern_sqlite_prepare(kern_sqlite_db *h, const uint8_t *sql, size_t sql_len) {
    if (h == NULL || h->db == NULL) {
        return NULL;
    }
    db_clear_err(h);
    if (has_embedded_nul(sql, sql_len)) {
        db_set_msg(h, SQLITE_MISUSE, SQLITE_MISUSE, "SQL string contains NUL byte");
        return NULL;
    }
    if (sql_len > (size_t)INT_MAX - 1) {
        db_set_msg(h, SQLITE_TOOBIG, SQLITE_TOOBIG, "SQL statement exceeds maximum length");
        return NULL;
    }

    char *csql = dup_cstr(sql, sql_len);
    if (csql == NULL) {
        db_set_msg(h, SQLITE_NOMEM, SQLITE_NOMEM, "out of memory allocating SQL buffer");
        return NULL;
    }

    sqlite3_stmt *raw = NULL;
    const char *tail = NULL;
    int rc = sqlite3_prepare_v2(h->db, csql, (int)sql_len, &raw, &tail);
    if (rc != SQLITE_OK) {
        free(csql);
        db_capture_err(h, rc);
        return NULL;
    }
    if (raw == NULL) {
        free(csql);
        db_set_msg(h, SQLITE_MISUSE, SQLITE_MISUSE, "empty SQL statement");
        return NULL;
    }

    /* Check if trailing SQL contains another statement or a syntax error. */
    if (tail != NULL) {
        size_t consumed = (size_t)(tail - csql);
        if (consumed < sql_len) {
            size_t rem = sql_len - consumed;
            sqlite3_stmt *extra = NULL;
            int tail_rc = sqlite3_prepare_v2(h->db, tail, (int)rem, &extra, NULL);
            if (tail_rc != SQLITE_OK) {
                (void)sqlite3_finalize(raw);
                free(csql);
                db_capture_err(h, tail_rc);
                return NULL;
            }
            if (extra != NULL) {
                (void)sqlite3_finalize(extra);
                (void)sqlite3_finalize(raw);
                free(csql);
                db_set_msg(
                    h,
                    SQLITE_MISUSE,
                    SQLITE_MISUSE,
                    "prepare expects a single SQL statement; use exec for multiple statements"
                );
                return NULL;
            }
        }
    }
    free(csql);

    kern_sqlite_stmt *s = (kern_sqlite_stmt *)calloc(1, sizeof(kern_sqlite_stmt));
    if (s == NULL) {
        (void)sqlite3_finalize(raw);
        db_set_msg(h, SQLITE_NOMEM, SQLITE_NOMEM, "out of memory allocating statement handle");
        return NULL;
    }

    atomic_fetch_add_explicit(&h->refs, 1, memory_order_relaxed);
    atomic_fetch_add_explicit(&h->stmts, 1, memory_order_release);
    s->owner = h;
    s->stmt = raw;
    return s;
}

kern_sqlite_db *kern_sqlite_stmt_db(const kern_sqlite_stmt *s) {
    if (s == NULL) {
        return NULL;
    }
    return s->owner;
}

int32_t kern_sqlite_stmt_finalize(
    kern_sqlite_stmt *s,
    int32_t *out_codes,
    uint8_t *out_msg,
    size_t out_msg_cap,
    size_t *out_msg_len
) {
    if (s == NULL) {
        return SQLITE_OK;
    }
    kern_sqlite_db *owner = s->owner;
    int rc = SQLITE_OK;
    if (s->stmt != NULL) {
        rc = sqlite3_finalize(s->stmt);
        s->stmt = NULL;
        if (rc != SQLITE_OK) {
            int32_t code = rc & 0xFF;
            int32_t ext = rc;
            const char *msg = NULL;
            if (owner != NULL && owner->db != NULL) {
                int32_t db_code = sqlite3_errcode(owner->db);
                int32_t db_ext = sqlite3_extended_errcode(owner->db);
                if (db_code != SQLITE_OK) {
                    code = db_code;
                    ext = db_ext;
                    msg = sqlite3_errmsg(owner->db);
                }
            }
            write_out_error(code, ext, msg, out_codes, out_msg, out_msg_cap, out_msg_len);
        }
    }
    free(s);
    if (owner != NULL) {
        atomic_fetch_sub_explicit(&owner->stmts, 1, memory_order_acq_rel);
        db_release_ref(owner);
    }
    return (int32_t)(rc & 0xFF);
}

void kern_sqlite_stmt_drop(kern_sqlite_stmt *s) {
    if (s == NULL) {
        return;
    }
    kern_sqlite_db *owner = s->owner;
    if (s->stmt != NULL) {
        (void)sqlite3_finalize(s->stmt);
        s->stmt = NULL;
    }
    free(s);
    if (owner != NULL) {
        atomic_fetch_sub_explicit(&owner->stmts, 1, memory_order_acq_rel);
        db_release_ref(owner);
    }
}

/* --- Parameter binding --- */

int32_t kern_sqlite_bind_parameter_count(const kern_sqlite_stmt *s) {
    if (s == NULL || s->stmt == NULL) {
        return 0;
    }
    return (int32_t)sqlite3_bind_parameter_count(s->stmt);
}

int32_t kern_sqlite_bind_parameter_index(
    const kern_sqlite_stmt *s,
    const uint8_t *name,
    size_t name_len
) {
    if (s == NULL || s->stmt == NULL || name_len == 0 || has_embedded_nul(name, name_len)) {
        return 0;
    }
    char *cname = dup_cstr(name, name_len);
    if (cname == NULL) {
        return 0;
    }
    int idx = sqlite3_bind_parameter_index(s->stmt, cname);
    free(cname);
    return (int32_t)idx;
}

static int32_t finish_bind(kern_sqlite_stmt *s, int rc) {
    if (rc != SQLITE_OK) {
        db_capture_err(s->owner, rc);
        return (int32_t)(rc & 0xFF);
    }
    return SQLITE_OK;
}

int32_t kern_sqlite_bind_null(kern_sqlite_stmt *s, int32_t index) {
    if (s == NULL || s->stmt == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(s->owner);
    return finish_bind(s, sqlite3_bind_null(s->stmt, (int)index));
}

int32_t kern_sqlite_bind_int64(kern_sqlite_stmt *s, int32_t index, int64_t value) {
    if (s == NULL || s->stmt == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(s->owner);
    return finish_bind(s, sqlite3_bind_int64(s->stmt, (int)index, (sqlite3_int64)value));
}

int32_t kern_sqlite_bind_double(kern_sqlite_stmt *s, int32_t index, double value) {
    if (s == NULL || s->stmt == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(s->owner);
    return finish_bind(s, sqlite3_bind_double(s->stmt, (int)index, value));
}

int32_t kern_sqlite_bind_text(
    kern_sqlite_stmt *s,
    int32_t index,
    const uint8_t *data,
    size_t len
) {
    if (s == NULL || s->stmt == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(s->owner);
    /*
     * sqlite3_bind_text* treats a NULL pointer as SQL NULL even when len == 0.
     * Pass a non-NULL sentinel for empty strings so "" binds as empty TEXT.
     */
    static const char empty_sentinel[1] = {0};
    const char *ptr = (len == 0) ? empty_sentinel : (const char *)data;
    if (len > 0 && data == NULL) {
        db_set_msg(s->owner, SQLITE_MISUSE, SQLITE_MISUSE, "null text buffer with non-zero length");
        return SQLITE_MISUSE;
    }
#if SQLITE_VERSION_NUMBER >= 3008007
    int rc = sqlite3_bind_text64(
        s->stmt, (int)index, ptr, (sqlite3_uint64)len, SQLITE_TRANSIENT, SQLITE_UTF8
    );
#else
    if (len > (size_t)INT_MAX) {
        db_set_msg(s->owner, SQLITE_TOOBIG, SQLITE_TOOBIG, "text parameter exceeds INT_MAX");
        return SQLITE_TOOBIG;
    }
    int rc = sqlite3_bind_text(s->stmt, (int)index, ptr, (int)len, SQLITE_TRANSIENT);
#endif
    return finish_bind(s, rc);
}

int32_t kern_sqlite_bind_blob(
    kern_sqlite_stmt *s,
    int32_t index,
    const uint8_t *data,
    size_t len
) {
    if (s == NULL || s->stmt == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(s->owner);
    /*
     * sqlite3_bind_blob* treats a NULL pointer as SQL NULL even when len == 0.
     * Pass a non-NULL sentinel for empty blobs so empty slices bind as X''.
     */
    static const uint8_t empty_sentinel[1] = {0};
    const void *ptr = (len == 0) ? (const void *)empty_sentinel : (const void *)data;
    if (len > 0 && data == NULL) {
        db_set_msg(s->owner, SQLITE_MISUSE, SQLITE_MISUSE, "null blob buffer with non-zero length");
        return SQLITE_MISUSE;
    }
#if SQLITE_VERSION_NUMBER >= 3008007
    int rc = sqlite3_bind_blob64(
        s->stmt, (int)index, ptr, (sqlite3_uint64)len, SQLITE_TRANSIENT
    );
#else
    if (len > (size_t)INT_MAX) {
        db_set_msg(s->owner, SQLITE_TOOBIG, SQLITE_TOOBIG, "blob parameter exceeds INT_MAX");
        return SQLITE_TOOBIG;
    }
    int rc = sqlite3_bind_blob(s->stmt, (int)index, ptr, (int)len, SQLITE_TRANSIENT);
#endif
    return finish_bind(s, rc);
}

int32_t kern_sqlite_clear_bindings(kern_sqlite_stmt *s) {
    if (s == NULL || s->stmt == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(s->owner);
    int rc = sqlite3_clear_bindings(s->stmt);
    return finish_bind(s, rc);
}

/* --- Stepping and resetting --- */

int32_t kern_sqlite_step(kern_sqlite_stmt *s) {
    if (s == NULL || s->stmt == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(s->owner);
    s->buf_ptr = NULL;
    s->buf_len = 0;
    int rc = sqlite3_step(s->stmt);
    if (rc == SQLITE_ROW || rc == SQLITE_DONE) {
        return (int32_t)rc;
    }
    db_capture_err(s->owner, rc);
    return (int32_t)(rc & 0xFF);
}

int32_t kern_sqlite_reset(kern_sqlite_stmt *s) {
    if (s == NULL || s->stmt == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(s->owner);
    s->buf_ptr = NULL;
    s->buf_len = 0;
    int rc = sqlite3_reset(s->stmt);
    if (rc != SQLITE_OK) {
        db_capture_err(s->owner, rc);
        return (int32_t)(rc & 0xFF);
    }
    return SQLITE_OK;
}

/* --- Column inspection and typed reads --- */

int32_t kern_sqlite_column_count(const kern_sqlite_stmt *s) {
    if (s == NULL || s->stmt == NULL) {
        return 0;
    }
    return (int32_t)sqlite3_column_count(s->stmt);
}

int32_t kern_sqlite_column_name_fetch(kern_sqlite_stmt *s, int32_t col) {
    if (s == NULL || s->stmt == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(s->owner);
    s->buf_ptr = NULL;
    s->buf_len = 0;
    int count = sqlite3_column_count(s->stmt);
    if (col < 0 || col >= count) {
        db_set_msg(s->owner, SQLITE_RANGE, SQLITE_RANGE, "column index out of range");
        return SQLITE_RANGE;
    }
    const char *name = sqlite3_column_name(s->stmt, (int)col);
    if (name == NULL) {
        db_capture_err(s->owner, SQLITE_NOMEM);
        return SQLITE_NOMEM;
    }
    s->buf_ptr = (const uint8_t *)name;
    s->buf_len = strlen(name);
    return SQLITE_OK;
}

int32_t kern_sqlite_column_type(kern_sqlite_stmt *s, int32_t col) {
    if (s == NULL || s->stmt == NULL) {
        return -1;
    }
    int count = sqlite3_column_count(s->stmt);
    if (col < 0 || col >= count) {
        db_set_msg(s->owner, SQLITE_RANGE, SQLITE_RANGE, "column index out of range");
        return -1;
    }
    return (int32_t)sqlite3_column_type(s->stmt, (int)col);
}

int64_t kern_sqlite_column_int64(const kern_sqlite_stmt *s, int32_t col) {
    if (s == NULL || s->stmt == NULL) {
        return 0;
    }
    return (int64_t)sqlite3_column_int64(s->stmt, (int)col);
}

double kern_sqlite_column_double(const kern_sqlite_stmt *s, int32_t col) {
    if (s == NULL || s->stmt == NULL) {
        return 0.0;
    }
    return sqlite3_column_double(s->stmt, (int)col);
}

int32_t kern_sqlite_column_text_fetch(kern_sqlite_stmt *s, int32_t col) {
    if (s == NULL || s->stmt == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(s->owner);
    s->buf_ptr = NULL;
    s->buf_len = 0;
    int count = sqlite3_column_count(s->stmt);
    if (col < 0 || col >= count) {
        db_set_msg(s->owner, SQLITE_RANGE, SQLITE_RANGE, "column index out of range");
        return SQLITE_RANGE;
    }
    if (sqlite3_column_type(s->stmt, (int)col) != SQLITE_TEXT) {
        db_set_msg(s->owner, SQLITE_MISMATCH, SQLITE_MISMATCH, "column is not TEXT");
        return SQLITE_MISMATCH;
    }
    const unsigned char *p = sqlite3_column_text(s->stmt, (int)col);
    int n = sqlite3_column_bytes(s->stmt, (int)col);
    if (p == NULL && sqlite3_errcode(s->owner->db) == SQLITE_NOMEM) {
        db_capture_err(s->owner, SQLITE_NOMEM);
        return SQLITE_NOMEM;
    }
    s->buf_ptr = (const uint8_t *)p;
    s->buf_len = n > 0 ? (size_t)n : 0;
    return SQLITE_OK;
}

int32_t kern_sqlite_column_blob_fetch(kern_sqlite_stmt *s, int32_t col) {
    if (s == NULL || s->stmt == NULL) {
        return SQLITE_MISUSE;
    }
    db_clear_err(s->owner);
    s->buf_ptr = NULL;
    s->buf_len = 0;
    int count = sqlite3_column_count(s->stmt);
    if (col < 0 || col >= count) {
        db_set_msg(s->owner, SQLITE_RANGE, SQLITE_RANGE, "column index out of range");
        return SQLITE_RANGE;
    }
    if (sqlite3_column_type(s->stmt, (int)col) != SQLITE_BLOB) {
        db_set_msg(s->owner, SQLITE_MISMATCH, SQLITE_MISMATCH, "column is not BLOB");
        return SQLITE_MISMATCH;
    }
    const void *p = sqlite3_column_blob(s->stmt, (int)col);
    int n = sqlite3_column_bytes(s->stmt, (int)col);
    if (p == NULL && n == 0 && sqlite3_errcode(s->owner->db) == SQLITE_NOMEM) {
        db_capture_err(s->owner, SQLITE_NOMEM);
        return SQLITE_NOMEM;
    }
    s->buf_ptr = (const uint8_t *)p;
    s->buf_len = n > 0 ? (size_t)n : 0;
    return SQLITE_OK;
}

const uint8_t *kern_sqlite_stmt_buf_ptr(const kern_sqlite_stmt *s) {
    if (s == NULL) {
        return NULL;
    }
    return s->buf_ptr;
}

size_t kern_sqlite_stmt_buf_len(const kern_sqlite_stmt *s) {
    if (s == NULL) {
        return 0;
    }
    return s->buf_len;
}
