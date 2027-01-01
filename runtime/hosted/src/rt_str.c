// kern hosted runtime: std/str floating-point text.
// Included by kern_rt.c; see kern_rt.h for the entries.

// ---- std/str floating-point text (specs/float-text) ----
//
// Foreign code can change LC_NUMERIC. Use the C locale only on the
// calling thread during conversion, then restore its previous locale.
// Share the immutable locale for the process lifetime.
#include <locale.h>
#ifdef __APPLE__
#include <xlocale.h>
#endif

static pthread_once_t kern_float_once = PTHREAD_ONCE_INIT;
static locale_t kern_float_locale;

static void kern_float_locale_init(void) {
    kern_float_locale = newlocale(LC_NUMERIC_MASK, "C", (locale_t)0);
}

static locale_t kern_float_enter(const kern_loc *at) {
    pthread_once(&kern_float_once, kern_float_locale_init);
    if (!kern_float_locale) kern_trap_loc(9, at);
    locale_t previous = uselocale(kern_float_locale);
    if (!previous) kern_trap_loc(9, at);
    return previous;
}

static int kern_f64_bits_eq(double a, uint64_t bbits) {
    uint64_t abits;
    memcpy(&abits, &a, sizeof abits);
    return abits == bbits;
}

// kern_str_f64_digits writes the round-trip digits of a finite v in
// exponent form ([-]d[.ddd]e+XX): the fewest correctly rounded
// significant digits, 1 to 17, that read back as v. Returns the length.
int64_t kern_str_f64_digits(double v, char *buf, int64_t n) {
    locale_t previous = kern_float_enter(NULL);
    uint64_t bits;
    memcpy(&bits, &v, sizeof bits);
    char tmp[40];
    int len = 0;
    if ((bits << 1) == 0) {
        const char *z = (bits >> 63) ? "-0e+00" : "0e+00";
        len = (bits >> 63) ? 6 : 5;
        kern_copy(tmp, z, (size_t)len);
    } else if ((bits & ((1ull << 52) - 1)) == 0 && ((bits >> 52) & 0x7ffu) > 1u) {
        // Normal powers of two have an asymmetric round-back interval
        // [v - ulp/4, v + ulp/2], so round-tripping is not guaranteed
        // monotone in p; scan linearly.
        for (int p = 1; p <= 17; p++) {
            len = snprintf(tmp, sizeof tmp, "%.*e", p - 1, v);
            if (p == 17 || kern_f64_bits_eq(strtod(tmp, NULL), bits)) break;
        }
    } else {
        // Every other finite nonzero double has a symmetric round-back
        // interval and the p-digit decimal grid embeds in the (p+1)-digit
        // grid, so round-tripping is monotone in p. Most finite doubles
        // need 15..17 digits: probe 15 and 16 first and binary-search
        // [1..15] only when 15 already round-trips.
        len = snprintf(tmp, sizeof tmp, "%.*e", 14, v);
        if (!kern_f64_bits_eq(strtod(tmp, NULL), bits)) {
            len = snprintf(tmp, sizeof tmp, "%.*e", 15, v);
            if (!kern_f64_bits_eq(strtod(tmp, NULL), bits)) {
                len = snprintf(tmp, sizeof tmp, "%.*e", 16, v);
            }
        } else {
            int lo = 1, hi = 15;
            char probe[40];
            while (lo < hi) {
                int mid = (lo + hi) / 2;
                int plen = snprintf(probe, sizeof probe, "%.*e", mid - 1, v);
                if (kern_f64_bits_eq(strtod(probe, NULL), bits)) {
                    hi = mid;
                    len = plen;
                    kern_copy(tmp, probe, (size_t)plen);
                } else {
                    lo = mid + 1;
                }
            }
        }
    }
    uselocale(previous);
    if (n < 0) n = 0;
    if (len > n) len = (int)n;
    kern_copy(buf, tmp, (size_t)len);
    return len;
}

// kern_str_parse_f64 is the correctly rounded value of text already
// checked to be one JSON number (±Inf when it overflows). strtod needs a
// NUL-terminated string: the text is copied to the stack when it fits and
// to the heap otherwise, where a failed allocation traps oom at the call.
double kern_str_parse_f64(const char *p, int64_t n, const kern_loc *at) {
    char small[1024];
    char *s = small;
    if (n < 0 || n >= (int64_t)sizeof small) {
        if (n < 0 || (uint64_t)n >= SIZE_MAX) kern_trap_loc(9, at);
        s = malloc((size_t)n + 1);
        if (s == NULL) kern_trap_loc(9, at);
    }
    kern_copy(s, p, (size_t)n);
    s[n] = 0;
    locale_t previous = kern_float_enter(at);
    double v = strtod(s, NULL);
    uselocale(previous);
    if (s != small) free(s);
    return v;
}
