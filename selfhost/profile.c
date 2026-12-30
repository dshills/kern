// Linked only by kern profile. Shared counters survive exit(), traps and
// thread termination without installing an exit hook or signal handler.
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

// Same location records passed to kern_set_fn_locs. The dotted symbol
// cannot collide with a Kern extern declaration.
typedef struct { int64_t start, end; const char *file, *name; } location;
void *profile_open(char **argv, const location *rows, uint64_t n)
    __asm__("kern.profile.open");

void *profile_open(char **argv, const location *rows, uint64_t n) {
    // The driver launches the temporary executable by its absolute path.
    // Use that directory so a program's cwd, args and environment are intact.
    size_t pathlen = strlen(argv[0]) + sizeof(".profile");
    char *path = malloc(pathlen);
    if (!path) return NULL;
    snprintf(path, pathlen, "%s.profile", argv[0]);
    int fd = open(path, O_RDWR | O_CREAT | O_EXCL | O_CLOEXEC, 0600);
    free(path);
    if (fd < 0) return NULL;

    // A little-endian count, pairs of zeroed 64-bit counters, then the
    // corresponding NUL-terminated display names in location order.
    size_t header = sizeof(uint64_t) * (1 + 2 * n), size = header;
    for (uint64_t i = 0; i < n; ++i) size += strlen(rows[i].name) + 1;
    void *map = MAP_FAILED;
    if (!ftruncate(fd, (off_t)size))
        map = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    close(fd);
    if (map == MAP_FAILED) return NULL;
    uint64_t *words = map;
    words[0] = n;
    char *name = (char *)map + header;
    for (uint64_t i = 0; i < n; ++i) {
        size_t len = strlen(rows[i].name) + 1;
        memcpy(name, rows[i].name, len);
        name += len;
    }
    return words + 1;
}
