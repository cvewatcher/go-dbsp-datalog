/* Counts the allocations of a program, as the runtime of Go does for its own, and gives
   its peak of memory:
   MALLOC_COUNT=file LD_PRELOAD=malloc.so program */
#include <errno.h>
#include <stdatomic.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

extern void *__libc_malloc(size_t);
extern void *__libc_calloc(size_t, size_t);
extern void *__libc_realloc(void *, size_t);
extern void *__libc_memalign(size_t, size_t);

static atomic_ulong bytes, count;

static void add(size_t n) {
    atomic_fetch_add_explicit(&bytes, n, memory_order_relaxed);
    atomic_fetch_add_explicit(&count, 1, memory_order_relaxed);
}

void *malloc(size_t n) { add(n); return __libc_malloc(n); }
void *calloc(size_t n, size_t m) { add(n * m); return __libc_calloc(n, m); }
void *realloc(void *p, size_t n) { add(n); return __libc_realloc(p, n); }
void *memalign(size_t a, size_t n) { add(n); return __libc_memalign(a, n); }
void *aligned_alloc(size_t a, size_t n) { return memalign(a, n); }
int posix_memalign(void **p, size_t a, size_t n) {
    *p = memalign(a, n);
    return *p ? 0 : ENOMEM;
}

__attribute__((destructor)) static void report(void) {
    unsigned long b = bytes, c = count;
    const char *path = getenv("MALLOC_COUNT");
    FILE *f = path ? fopen(path, "w") : NULL;
    if (f) {
        unsigned long peak = 0;
        char line[256];
        FILE *s = fopen("/proc/self/status", "r");
        while (s && fgets(line, sizeof line, s))
            if (sscanf(line, "VmHWM: %lu", &peak) == 1)
                break;
        fprintf(f, "%lu %lu %lu\n", b, c, peak * 1024);
        fclose(f);
    }
}
