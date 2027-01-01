// Times one stage call at a time. stdin holds the mesh kind, warm-up frames
// and timed frames. stdout gets the results of the last frame, then the
// samples in milliseconds, three per frame (little endian).
#define _POSIX_C_SOURCE 200809L
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <time.h>

extern uint32_t state_bytes(void), palette_at(void), posed_bytes(void);
extern int32_t init(void *, uint32_t);
extern int32_t call(void *, uint32_t);

static double now(void) {
    struct timespec t;
    if (clock_gettime(CLOCK_MONOTONIC, &t)) abort();
    return t.tv_sec * 1000.0 + t.tv_nsec * 1e-6;
}

int32_t measure(void) {
    uint32_t config[3];
    if (fread(config, sizeof config, 1, stdin) != 1) return 1;
    uint32_t kind = config[0], warm = config[1], frames = config[2];
    if (warm > 10000 || frames > 10000) return 2;
    uint32_t size = state_bytes();
    unsigned char *state = calloc(1, size);
    double *samples = calloc(frames, 3 * sizeof(double));
    if (!state || !samples || init(state, kind)) return 3;
    for (uint32_t frame = 0; frame < warm + frames; frame++) {
        for (uint32_t stage = 0; stage < 3; stage++) {
            double start = now();
            int32_t failed = call(state, stage);
            double end = now();
            if (failed) return 4;
            if (frame >= warm) samples[3 * (frame - warm) + stage] = end - start;
        }
    }
    fwrite(state + palette_at(), 1, palette_at() / 2, stdout);
    fwrite(state + size - posed_bytes(), 1, posed_bytes(), stdout);
    fwrite(samples, 3 * sizeof(double), frames, stdout);
    free(samples);
    free(state);
    return fflush(stdout) || ferror(stdout) ? 5 : 0;
}
