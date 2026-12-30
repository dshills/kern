// Private Wasm codegen helpers. Compile with -O2 -ffreestanding -fno-builtin.
// These leaf operations must use only Wasm locals, never a linear stack frame.
typedef unsigned long long u64;
typedef unsigned char byte;
typedef __SIZE_TYPE__ size_t;

// The Wasm ABI passes the address of the 128-bit return slot before the
// low and high halves of each operand. Compute only the low 128 bits of
// the product. Stay in unsigned 64-bit operations to avoid calling ourselves.
// Keep the high half separate. LLVM otherwise recognizes a wide product
// during optimization and lowers it back into a recursive __multi3 call.
static __attribute__((noinline)) u64 mul_high(u64 lo, u64 hi, u64 b) {
    u64 mask = 0xffffffff;
    u64 p = lo * (b & mask);
    u64 q = hi * (b & mask) + (p >> 32);
    u64 r = lo * (b >> 32) + (q & mask);
    return hi * (b >> 32) + (q >> 32) + (r >> 32);
}

void __multi3(u64 *out, u64 a, u64 ah, u64 b, u64 bh) {
    out[0] = a * b;
    out[1] = mul_high(a & 0xffffffff, a >> 32, b) + a * bh + b * ah;
}

// Exact remainder by binary long division of the significands. The residue
// has at most 53 bits, even when the quotient would overflow a double.
// All operations on finite inputs are exact, including conversion back to
// binary32 for fmodf (the remainder of two floats is representable as float).
typedef union { double d; u64 bits; } number;

double fmod(double x, double y) {
    const u64 sign = 1ULL << 63, unit = 1ULL << 52, inf = 2047 * unit;
    number a = {.d = x}, b = {.d = y};
    u64 s = a.bits & sign, m = a.bits & ~sign, n = b.bits & ~sign;
    if (m >= inf || n > inf || !n)
        return __builtin_nan("");
    if (m < n)
        return x;

    int ex = m >> 52, ey = n >> 52;
    m &= unit - 1;
    n &= unit - 1;
    if (ex) m |= unit;
    else ex = 1;
    if (ey) n |= unit;
    else ey = 1;
    while (m < unit) { m <<= 1; --ex; }
    while (n < unit) { n <<= 1; --ey; }

    while (ex > ey) {
        if (m >= n) m -= n;
        m <<= 1;
        --ex;
    }
    if (m >= n) m -= n;
    if (!m)
        return (number){.bits = s}.d;
    while (m < unit) { m <<= 1; --ey; }
    u64 result = ey > 0 ? (u64)ey * unit + (m - unit) : m >> (1 - ey);
    return (number){.bits = s | result}.d;
}

float fmodf(float x, float y) {
    return (float)fmod(x, y);
}

// Bulk memory is enabled on the target. These routines also cover codegen
// paths that choose library calls for variable length memory operations.
void *memcpy(void *dst, const void *src, size_t len) {
    byte *d = dst;
    const byte *s = src;
    for (size_t i = 0; i < len; ++i) d[i] = s[i];
    return dst;
}

void *memmove(void *dst, const void *src, size_t len) {
    byte *d = dst;
    const byte *s = src;
    if ((size_t)d < (size_t)s)
        return memcpy(dst, src, len);
    while (len) { --len; d[len] = s[len]; }
    return dst;
}

void *memset(void *dst, int c, size_t len) {
    byte *d = dst;
    for (size_t i = 0; i < len; ++i) d[i] = (byte)c;
    return dst;
}

int memcmp(const void *a, const void *b, size_t len) {
    const byte *x = a, *y = b;
    for (size_t i = 0; i < len; ++i)
        if (x[i] != y[i]) return (int)x[i] - (int)y[i];
    return 0;
}

int bcmp(const void *a, const void *b, size_t len) {
    return memcmp(a, b, len);
}
