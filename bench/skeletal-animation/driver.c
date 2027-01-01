// Node supplies identical v1 inputs for both targets. Return setup and final
// frames for independent checks, then timings in milliseconds (little endian).
#define _POSIX_C_SOURCE 200809L
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <time.h>

extern uint32_t state_bytes(void);
extern int32_t init(void *, uint32_t);
extern int32_t evaluate(void *, uint32_t);
extern int32_t deform(void *);
extern int32_t submit(void *, void *, void *, uint32_t);

static double now(void) {
    struct timespec t;
    if (clock_gettime(CLOCK_MONOTONIC, &t)) abort();
    return t.tv_sec * 1000.0 + t.tv_nsec * 1e-6;
}

int32_t measure(void) {
    uint32_t config[4];
    if (fread(config, sizeof config, 1, stdin) != 1) return 1;
    uint32_t actors = config[0], capacity = config[1], warm = config[2], frames = config[3];
    uint32_t size = state_bytes();
    if (size > 16777216 || capacity > 16777216 || warm > 10000 || frames > 10000) return 2;
    void *state = calloc(1, size), *output = malloc(capacity);
    double *samples = calloc(frames, 4 * sizeof(double));
    if (!state || !output || !samples || init(state, actors)) return 3;
    fwrite(&size, sizeof size, 1, stdout);
    int32_t update = 0;
    for (uint32_t tick = 0; tick <= warm + frames; tick++) {
        _Alignas(16) unsigned char input[80];
        if (fread(input, sizeof input, 1, stdin) != 1) return 4;
        double a = now();
        int e = evaluate(state, tick);
        double b = now();
        int d = deform(state);
        double c = now();
        int32_t n = submit(state, input, output, capacity);
        double end = now();
        if (e || d || n < 16 || (uint32_t)n > capacity) return 5;
        if (tick == 1) update = n;
        if (tick && n != update) return 6;
        if (!tick || tick == warm + frames) fwrite(output, 1, n, stdout);
        if (tick > warm) {
            double *row = samples + 4 * (tick - warm - 1);
            row[0] = b-a;
            row[1] = c-b;
            row[2] = end-c;
            row[3] = end-a;
        }
    }
    fwrite(samples, 4 * sizeof(double), frames, stdout);
    free(samples);
    free(output);
    free(state);
    return ferror(stdout) ? 7 : 0;
}
