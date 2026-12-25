#include "helper_common.h"

#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

#if defined(__APPLE__)
#include <libkern/OSCacheControl.h>
#include <pthread.h>
#endif

#ifndef MAP_ANON
#define MAP_ANON MAP_ANONYMOUS
#endif

static const char *detect_platform(void) {
#if defined(__APPLE__)
#if defined(__aarch64__) || defined(__arm64__)
    return "darwin-arm64-64";
#elif defined(__x86_64__)
    return "darwin-x86_64-64";
#else
    return "darwin-unknown-64";
#endif
#elif defined(__linux__)
#if defined(__aarch64__) || defined(__arm64__)
    return "linux-aarch64-64";
#elif defined(__x86_64__)
    return "linux-x86_64-64";
#elif defined(__i386__)
    return "linux-x86-32";
#else
    return "linux-unknown-64";
#endif
#else
    return "unix-unknown-64";
#endif
}

static int read_exact(uint8_t *dst, size_t len) {
    size_t done = 0;
    while (done < len) {
        ssize_t n = read(STDIN_FILENO, dst + done, len - done);
        if (n < 0) {
            if (errno == EINTR) continue;
            return -1;
        }
        if (n == 0) {
            return -1;
        }
        done += (size_t)n;
    }
    return 0;
}

static size_t round_up_page(size_t n) {
    long ps = sysconf(_SC_PAGESIZE);
    size_t page = (ps > 0) ? (size_t)ps : 4096u;
    size_t rem = n % page;
    return rem == 0 ? n : (n + (page - rem));
}

typedef long (*sc_fn_t)(void *, size_t);

int main(void) {
    /* Put helper in its own process group for deterministic group kill on timeout. */
    (void)setpgid(0, 0);

    uint8_t hbuf[NNHP_HEADER_SIZE];
    if (read_exact(hbuf, sizeof(hbuf)) != 0) {
        fprintf(stderr, "NNHP_ERR:bad_frame:truncated stdin header\n");
        return NNHP_EXIT_BAD_FRAME;
    }

    nnhp_header_t hdr;
    int prc = nnhp_parse_header(hbuf, &hdr);
    if (prc != 0) {
        fprintf(stderr, "NNHP_ERR:bad_frame:invalid NNHP header (%d)\n", prc);
        return NNHP_EXIT_BAD_FRAME;
    }

    if (hdr.mode == NNHP_MODE_PROBE) {
        fprintf(stdout, "NNHP_OK platform=%s pid=%ld\n", detect_platform(), (long)getpid());
        fflush(stdout);
        return 0;
    }

    if (hdr.mode == NNHP_MODE_PE) {
        fprintf(stderr, "NNHP_ERR:unsupported_platform:Windows PE execution requires Windows target\n");
        fflush(stderr);
        return NNHP_EXIT_UNSUPPORTED;
    }

    if (hdr.mode != NNHP_MODE_SHELLCODE) {
        fprintf(stderr, "NNHP_ERR:bad_frame:unsupported mode %u\n", (unsigned)hdr.mode);
        return NNHP_EXIT_BAD_FRAME;
    }

    if (hdr.payload_len == 0 || hdr.entry_offset >= hdr.payload_len) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:payload_len=%u entry_offset=%u out of bounds\n",
                (unsigned)hdr.payload_len, (unsigned)hdr.entry_offset);
        return NNHP_EXIT_BAD_PAYLOAD;
    }

    uint8_t *payload = (uint8_t *)malloc(hdr.payload_len);
    if (!payload) {
        fprintf(stderr, "NNHP_ERR:oom:failed to allocate payload buffer\n");
        return NNHP_EXIT_MEM_PROT;
    }
    if (read_exact(payload, hdr.payload_len) != 0) {
        free(payload);
        fprintf(stderr, "NNHP_ERR:bad_frame:truncated shellcode payload\n");
        return NNHP_EXIT_BAD_FRAME;
    }

    uint8_t *arg_buf = NULL;
    if (hdr.arg_len > 0) {
        arg_buf = (uint8_t *)calloc(1, hdr.arg_len + 1);
        if (!arg_buf) {
            free(payload);
            fprintf(stderr, "NNHP_ERR:oom:failed to allocate arg buffer\n");
            return NNHP_EXIT_MEM_PROT;
        }
        if (read_exact(arg_buf, hdr.arg_len) != 0) {
            free(arg_buf);
            free(payload);
            fprintf(stderr, "NNHP_ERR:bad_frame:truncated argument bytes\n");
            return NNHP_EXIT_BAD_FRAME;
        }
    }

    size_t alloc_size = round_up_page((size_t)hdr.payload_len);
    void *mem = NULL;

#if defined(__APPLE__) && (defined(__aarch64__) || defined(__arm64__))
    /* Try standard W^X mmap+mprotect first, then MAP_JIT fallback if denied. */
    mem = mmap(NULL, alloc_size, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANON, -1, 0);
    if (mem != MAP_FAILED) {
        memcpy(mem, payload, hdr.payload_len);
        sys_icache_invalidate(mem, hdr.payload_len);
        if (mprotect(mem, alloc_size, PROT_READ | PROT_EXEC) != 0) {
            munmap(mem, alloc_size);
            mem = MAP_FAILED;
        }
    }
    if (mem == MAP_FAILED) {
#ifdef MAP_JIT
        mem = mmap(NULL, alloc_size, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANON | MAP_JIT, -1, 0);
        if (mem != MAP_FAILED) {
            pthread_jit_write_protect_np(0);
            memcpy(mem, payload, hdr.payload_len);
            sys_icache_invalidate(mem, hdr.payload_len);
            pthread_jit_write_protect_np(1);
        }
#endif
    }
    if (mem == MAP_FAILED) {
        fprintf(stderr, "NNHP_ERR:mem_protect:mmap/mprotect RX failed errno=%d (%s)\n", errno, strerror(errno));
        free(arg_buf);
        free(payload);
        return NNHP_EXIT_MEM_PROT;
    }
#else
    mem = mmap(NULL, alloc_size, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANON, -1, 0);
    if (mem == MAP_FAILED) {
        fprintf(stderr, "NNHP_ERR:mem_protect:mmap RW failed errno=%d (%s)\n", errno, strerror(errno));
        free(arg_buf);
        free(payload);
        return NNHP_EXIT_MEM_PROT;
    }
    memcpy(mem, payload, hdr.payload_len);
    __builtin___clear_cache((char *)mem, (char *)mem + hdr.payload_len);
#if defined(__APPLE__)
    sys_icache_invalidate(mem, hdr.payload_len);
#endif
    if (mprotect(mem, alloc_size, PROT_READ | PROT_EXEC) != 0) {
        fprintf(stderr, "NNHP_ERR:mem_protect:mprotect RX failed errno=%d (%s)\n", errno, strerror(errno));
        munmap(mem, alloc_size);
        free(arg_buf);
        free(payload);
        return NNHP_EXIT_MEM_PROT;
    }
#endif

    free(payload);
    fflush(stdout);
    fflush(stderr);

    sc_fn_t entry = (sc_fn_t)((uintptr_t)((uint8_t *)mem + hdr.entry_offset));
    long rc = entry((void *)arg_buf, (size_t)hdr.arg_len);

    fflush(stdout);
    fflush(stderr);
    munmap(mem, alloc_size);
    free(arg_buf);
    return (int)(rc & 0x7fL);
}
