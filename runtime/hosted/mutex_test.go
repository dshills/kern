package hosted

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Force the slow path without guessing how long the initial retries take.
// A waiter that has registered as contended must inherit the wake obligation,
// even when it finds the mutex free on its first attempt after waking.
func TestMutexContendedHandoff(t *testing.T) {
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang not on PATH")
	}
	const driver = `
#include <assert.h>

// A newly created thread can acquire immediately, even after a previous
// thread using the same pthread ID has exited. Alternate both entry paths.
static void *first_lock(void *arg) {
    kern_mutex *mx = arg;
    uintptr_t self = (uintptr_t)pthread_self();
    for (int i = 0; i < 3; ++i) {
        if (i == 1) { assert(kern_mutex_try_lock(mx)); }
        else { assert(kern_mutex_lock(mx, NULL) == mx->data); }
        assert(atomic_load(&mx->owner) == self);
        assert(atomic_load(&mx->state) == 1);
        kern_mutex_unlock(mx);
        assert(!atomic_load(&mx->owner));
    }
    return NULL;
}

static void *take_after_wait(void *arg) {
    kern_mutex *mx = arg;
    uint64_t *value = kern_mutex_lock(mx, NULL);
    assert(atomic_load(&mx->state) == 2);
    assert(atomic_load(&mx->owner) == kern_self());
    assert(*value == 41);
    *value += 1;
    kern_mutex_unlock(mx);
    return NULL;
}

static void *increment(void *arg) {
    kern_mutex *mx = arg;
    for (unsigned i = 0; i < 10000; ++i) {
        uint64_t *value = kern_mutex_lock(mx, NULL);
        assert(atomic_load(&mx->owner) == kern_self());
        *value += 1;
        kern_mutex_unlock(mx);
    }
    return NULL;
}

int main(void) {
    uint64_t initial = 0;
    kern_mutex *mx = kern_mutex_new(sizeof initial, &initial, NULL);
    // Model a release between the failed CAS and the retry. Even a free
    // word must not be taken as 1 after the failure observed state 2.
    assert(!kern_mutex_retry(mx, 2));
    assert(atomic_load(&mx->state) == 0);
#if (defined(__linux__) && defined(__x86_64__)) || (defined(__APPLE__) && defined(__aarch64__))
    assert(kern_mutex_retry(mx, 1));
    assert(atomic_load(&mx->state) == 1);
    kern_mutex_release(mx);
#endif
    pthread_t waiter;
    for (int i = 0; i < 4; ++i) {
        assert(pthread_create(&waiter, NULL, first_lock, mx) == 0);
        assert(pthread_join(waiter, NULL) == 0);
    }
    uint64_t *value = kern_mutex_lock(mx, NULL);
    assert(atomic_load(&mx->state) == 1);
    assert(pthread_create(&waiter, NULL, take_after_wait, mx) == 0);
    while (atomic_load(&mx->state) != 2) sched_yield();
    assert(!kern_mutex_try_lock(mx));
    *value = 41;
    kern_mutex_unlock(mx);
    assert(pthread_join(waiter, NULL) == 0);
    assert(atomic_load(&mx->state) == 0);
    assert(atomic_load(&mx->owner) == 0);

    // Mix fresh arrivals with threads returning from the park.
    pthread_t workers[8];
    for (unsigned i = 0; i < 8; ++i)
        assert(pthread_create(&workers[i], NULL, increment, mx) == 0);
    for (unsigned i = 0; i < 8; ++i)
        assert(pthread_join(workers[i], NULL) == 0);
    assert(kern_mutex_try_lock(mx));
    assert(*(uint64_t *)kern_mutex_data(mx) == 80042);
    kern_mutex_unlock(mx);
    // Reinitialize exactly the same storage to model allocator reuse.
    // A fresh mutex at that address must not match the old binding.
    kern_condvar *cv = kern_condvar_new(NULL);
    kern_mutex_lock(mx, NULL);
    assert(kern_condvar_bind(cv, mx));
    assert(kern_condvar_bind(cv, mx));
    kern_mutex_unlock(mx);
    kern_mutex_init(mx, sizeof initial, &initial);
    kern_mutex_lock(mx, NULL);
    assert(!kern_condvar_bind(cv, mx));
    kern_mutex_unlock(mx);
    kern_condvar_drop(cv);
    kern_mutex_drop(mx, NULL);
    return 0;
}
`
	dir := t.TempDir()
	src, exe := filepath.Join(dir, "mutex.c"), filepath.Join(dir, "mutex")
	if err := os.WriteFile(src, []byte(Source+"\n"+driver), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(clang, "-O2", "-Wall", "-Wextra", "-Werror", "-o", exe, src, "-lpthread", "-lm").CombinedOutput(); err != nil {
		t.Fatalf("compile mutex driver: %v\n%s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, exe).CombinedOutput(); err != nil {
		t.Fatalf("mutex handoff: %v (context: %v)\n%s", err, ctx.Err(), out)
	}
}
