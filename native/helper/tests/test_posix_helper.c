#if defined(__APPLE__)
#define _DARWIN_C_SOURCE
#else
#define _GNU_SOURCE
#endif

#include "../helper_common.h"

#include <assert.h>
#include <errno.h>
#include <poll.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/types.h>
#include <sys/wait.h>
#include <unistd.h>

typedef struct {
    int exit_code;
    char stdout_buf[65536];
    size_t stdout_len;
    char stderr_buf[16384];
    size_t stderr_len;
} proc_result_t;

static int write_all(int fd, const void *buf, size_t len) {
    const uint8_t *p = (const uint8_t *)buf;
    size_t done = 0;
    while (done < len) {
        ssize_t n = write(fd, p + done, len - done);
        if (n < 0) {
            if (errno == EINTR) continue;
            return -1;
        }
        done += (size_t)n;
    }
    return 0;
}

static int read_exact(int fd, void *buf, size_t len) {
    uint8_t *p = (uint8_t *)buf;
    size_t done = 0;
    while (done < len) {
        ssize_t n = read(fd, p + done, len - done);
        if (n < 0) {
            if (errno == EINTR) continue;
            return -1;
        }
        if (n == 0) return -1;
        done += (size_t)n;
    }
    return 0;
}

static void drain_fd(int fd, char *dst, size_t cap, size_t *out_len) {
    size_t total = 0;
    for (;;) {
        if (total + 1 >= cap) break;
        ssize_t n = read(fd, dst + total, cap - 1 - total);
        if (n < 0) {
            if (errno == EINTR) continue;
            break;
        }
        if (n == 0) break;
        total += (size_t)n;
    }
    dst[total] = '\0';
    *out_len = total;
}

static proc_result_t run_oneshot(const char *bin_path, const uint8_t *stdin_data, size_t stdin_len) {
    proc_result_t res;
    memset(&res, 0, sizeof(res));
    int in_p[2], out_p[2], err_p[2];
    assert(pipe(in_p) == 0);
    assert(pipe(out_p) == 0);
    assert(pipe(err_p) == 0);

    pid_t pid = fork();
    assert(pid >= 0);
    if (pid == 0) {
        dup2(in_p[0], STDIN_FILENO);
        dup2(out_p[1], STDOUT_FILENO);
        dup2(err_p[1], STDERR_FILENO);
        close(in_p[0]); close(in_p[1]);
        close(out_p[0]); close(out_p[1]);
        close(err_p[0]); close(err_p[1]);
        execl(bin_path, bin_path, (char *)NULL);
        _exit(127);
    }
    close(in_p[0]);
    close(out_p[1]);
    close(err_p[1]);

    if (stdin_len > 0) {
        assert(write_all(in_p[1], stdin_data, stdin_len) == 0);
    }
    close(in_p[1]);

    drain_fd(out_p[0], res.stdout_buf, sizeof(res.stdout_buf), &res.stdout_len);
    drain_fd(err_p[0], res.stderr_buf, sizeof(res.stderr_buf), &res.stderr_len);
    close(out_p[0]);
    close(err_p[0]);

    int st = 0;
    assert(waitpid(pid, &st, 0) == pid);
    res.exit_code = WIFEXITED(st) ? WEXITSTATUS(st) : -1;
    return res;
}

static void build_v1_hdr(uint8_t *buf, uint8_t mode, uint16_t flags, uint32_t entry_off, uint32_t payload_len, uint32_t arg_len) {
    buf[0] = HLP_MAGIC_0; buf[1] = HLP_MAGIC_1; buf[2] = HLP_MAGIC_2; buf[3] = HLP_MAGIC_3;
    buf[4] = HLP_VERSION;
    buf[5] = mode;
    hlp_write_be16(buf + 6, flags);
    hlp_write_be32(buf + 8, entry_off);
    hlp_write_be32(buf + 12, payload_len);
    hlp_write_be32(buf + 16, arg_len);
}

static void build_v2_hdr(uint8_t *buf, uint8_t mode, uint16_t flags, uint32_t entry_off,
                         uint32_t payload_len, uint32_t arg_len,
                         uint32_t bof_entry_len, uint32_t bof_args_len, uint32_t cmdline_len, uint32_t sec_flags) {
    build_v1_hdr(buf, mode, flags, entry_off, payload_len, arg_len);
    buf[4] = HLP_VERSION_2;
    hlp_write_be32(buf + 20, bof_entry_len);
    hlp_write_be32(buf + 24, bof_args_len);
    hlp_write_be32(buf + 28, cmdline_len);
    hlp_write_be32(buf + 32, sec_flags);
}

static void send_pty_subframe(int fd, uint8_t sub_type, const void *payload, uint32_t len) {
    uint8_t hdr[5];
    hdr[0] = sub_type;
    hlp_write_be32(hdr + 1, len);
    assert(write_all(fd, hdr, sizeof(hdr)) == 0);
    if (len > 0 && payload != NULL) {
        assert(write_all(fd, payload, len) == 0);
    }
}

static int recv_pty_subframe(int fd, uint8_t *sub_type, uint8_t *buf, size_t cap, uint32_t *out_len) {
    uint8_t hdr[5];
    if (read_exact(fd, hdr, sizeof(hdr)) != 0) return -1;
    *sub_type = hdr[0];
    uint32_t len = hlp_be32(hdr + 1);
    assert(len < cap);
    if (len > 0) {
        if (read_exact(fd, buf, len) != 0) return -1;
    }
    buf[len] = '\0';
    *out_len = len;
    return 0;
}

static size_t append_u16_str(uint8_t *dst, const char *s) {
    uint16_t len = (uint16_t)strlen(s);
    hlp_write_be16(dst, len);
    if (len > 0) memcpy(dst + 2, s, len);
    return 2u + len;
}

static void test_probe_and_errors(const char *bin) {
    uint8_t v1[HLP_HEADER_SIZE];
    build_v1_hdr(v1, HLP_MODE_PROBE, 0, 0, 0, 0);
    proc_result_t r = run_oneshot(bin, v1, sizeof(v1));
    assert(r.exit_code == 0);
    assert(strstr(r.stdout_buf, "HELPER_OK platform=") != NULL);
    assert(strstr(r.stdout_buf, "pid=") != NULL);

    uint8_t v2[HLP_V2_HEADER_SIZE];
    build_v2_hdr(v2, HLP_MODE_PROBE, 0, 0, 0, 0, 0, 0, 0, 0);
    r = run_oneshot(bin, v2, sizeof(v2));
    assert(r.exit_code == 0);
    assert(strstr(r.stdout_buf, "HELPER_OK platform=") != NULL);

    /* Bad magic */
    v1[0] = 'Z';
    r = run_oneshot(bin, v1, sizeof(v1));
    assert(r.exit_code == HLP_EXIT_BAD_FRAME);
    assert(strstr(r.stderr_buf, "HLP_ERR:bad_frame:") != NULL);

    /* Unsupported Windows modes on POSIX */
    uint8_t win_modes[3] = { HLP_MODE_PE, HLP_MODE_BOF, HLP_MODE_PRIV_BROKER };
    for (int i = 0; i < 3; i++) {
        build_v1_hdr(v1, win_modes[i], 0, 0, 0, 0);
        r = run_oneshot(bin, v1, sizeof(v1));
        assert(r.exit_code == HLP_EXIT_UNSUPPORTED);
        assert(strstr(r.stderr_buf, "HLP_ERR:unsupported_platform:") != NULL);
    }
    printf("  [PASS] probe v1/v2 + bad_frame + unsupported Windows modes\n");
}

static void test_shellcode(const char *bin) {
#if defined(__aarch64__) || defined(__arm64__)
    /* ldrb w0, [x0]; ret */
    const uint8_t sc[] = { 0x00, 0x00, 0x40, 0x39, 0xc0, 0x03, 0x5f, 0xd6 };
#elif defined(__x86_64__)
    /* movzx eax, byte ptr [rdi]; ret */
    const uint8_t sc[] = { 0x0f, 0xb6, 0x07, 0xc3 };
#else
    return;
#endif
    uint8_t frame[HLP_V2_HEADER_SIZE + sizeof(sc) + 4];
    build_v2_hdr(frame, HLP_MODE_SHELLCODE, 0, 0, sizeof(sc), 4, 0, 0, 0, HLP_SEC_STRICT_WX);
    memcpy(frame + HLP_V2_HEADER_SIZE, sc, sizeof(sc));
    frame[HLP_V2_HEADER_SIZE + sizeof(sc) + 0] = 37;
    frame[HLP_V2_HEADER_SIZE + sizeof(sc) + 1] = 0;
    frame[HLP_V2_HEADER_SIZE + sizeof(sc) + 2] = 0;
    frame[HLP_V2_HEADER_SIZE + sizeof(sc) + 3] = 0;

    proc_result_t r = run_oneshot(bin, frame, sizeof(frame));
    assert(r.exit_code == 37);
    printf("  [PASS] shellcode strict W^X execution returned expected arg byte 37\n");
}

static void wait_output_contains(int out_fd, const char *needle, char *accum, size_t *accum_len, size_t cap) {
    uint8_t frame[65536];
    for (;;) {
        if (strstr(accum, needle) != NULL) return;
        struct pollfd pfd;
        pfd.fd = out_fd;
        pfd.events = POLLIN;
        pfd.revents = 0;
        int pr = poll(&pfd, 1, 5000);
        assert(pr > 0);
        uint8_t st = 0;
        uint32_t flen = 0;
        assert(recv_pty_subframe(out_fd, &st, frame, sizeof(frame), &flen) == 0);
        assert(st == HLP_PTY_OUTPUT);
        size_t copy_len = flen;
        if (*accum_len + copy_len >= cap) {
            copy_len = cap - 1 - *accum_len;
        }
        memcpy(accum + *accum_len, frame, copy_len);
        *accum_len += copy_len;
        accum[*accum_len] = '\0';
    }
}

static void test_pty_interactive(const char *bin) {
    int in_p[2], out_p[2], err_p[2];
    assert(pipe(in_p) == 0);
    assert(pipe(out_p) == 0);
    assert(pipe(err_p) == 0);

    pid_t pid = fork();
    assert(pid >= 0);
    if (pid == 0) {
        dup2(in_p[0], STDIN_FILENO);
        dup2(out_p[1], STDOUT_FILENO);
        dup2(err_p[1], STDERR_FILENO);
        close(in_p[0]); close(in_p[1]);
        close(out_p[0]); close(out_p[1]);
        close(err_p[0]); close(err_p[1]);
        execl(bin, bin, (char *)NULL);
        _exit(127);
    }
    close(in_p[0]);
    close(out_p[1]);
    close(err_p[1]);

    /* Build PTY open metadata */
    uint8_t meta[512];
    size_t mlen = 0;
    hlp_write_be16(meta + mlen, 80); mlen += 2;
    hlp_write_be16(meta + mlen, 24); mlen += 2;
    mlen += append_u16_str(meta + mlen, "/bin/sh");
    mlen += append_u16_str(meta + mlen, "/tmp");
    hlp_write_be16(meta + mlen, 1); mlen += 2;
    mlen += append_u16_str(meta + mlen, "NOONE_PTY_TEST");
    mlen += append_u16_str(meta + mlen, "ok");
    mlen += append_u16_str(meta + mlen, "xterm-256color");
    meta[mlen++] = HLP_PTY_FLAG_ALLOW_PIPE_FALLBACK;

    uint8_t hdr[HLP_V2_HEADER_SIZE];
    build_v2_hdr(hdr, HLP_MODE_PTY, 0, 0, (uint32_t)mlen, 0, 0, 0, 0, HLP_SEC_STRICT_WX);
    assert(write_all(in_p[1], hdr, sizeof(hdr)) == 0);
    assert(write_all(in_p[1], meta, mlen) == 0);

    uint8_t fbuf[65536];
    uint8_t st = 0;
    uint32_t flen = 0;
    assert(recv_pty_subframe(out_p[0], &st, fbuf, sizeof(fbuf), &flen) == 0);
    assert(st == HLP_PTY_READY);
    assert(strstr((const char *)fbuf, "\"pty_mode\":\"pty\"") != NULL);
    assert(strstr((const char *)fbuf, "\"cols\":80") != NULL);
    assert(strstr((const char *)fbuf, "\"rows\":24") != NULL);

    char accum[131072];
    size_t accum_len = 0;
    accum[0] = '\0';

    /* 1. Verify env + initial stty size 24 80 */
    const char *cmd1 = "echo ENV=$NOONE_PTY_TEST; stty size\n";
    send_pty_subframe(in_p[1], HLP_PTY_INPUT, cmd1, (uint32_t)strlen(cmd1));
    wait_output_contains(out_p[0], "ENV=ok", accum, &accum_len, sizeof(accum));
    wait_output_contains(out_p[0], "24 80", accum, &accum_len, sizeof(accum));

    /* 2. Resize to 120x40 and verify stty size 40 120 */
    uint8_t rsz[4];
    hlp_write_be16(rsz, 120);
    hlp_write_be16(rsz + 2, 40);
    send_pty_subframe(in_p[1], HLP_PTY_RESIZE, rsz, sizeof(rsz));
    usleep(100000);
    const char *cmd2 = "stty size\n";
    send_pty_subframe(in_p[1], HLP_PTY_INPUT, cmd2, (uint32_t)strlen(cmd2));
    wait_output_contains(out_p[0], "40 120", accum, &accum_len, sizeof(accum));

    /* 3. SIGINT foreground sleep and exit 42 */
    const char *cmd3 = "sleep 30\n";
    send_pty_subframe(in_p[1], HLP_PTY_INPUT, cmd3, (uint32_t)strlen(cmd3));
    usleep(200000);
    uint8_t sig_int = 2;
    send_pty_subframe(in_p[1], HLP_PTY_SIGNAL, &sig_int, 1);
    usleep(150000);
    const char *cmd4 = "echo AFTER_SIGINT; exit 42\n";
    send_pty_subframe(in_p[1], HLP_PTY_INPUT, cmd4, (uint32_t)strlen(cmd4));
    wait_output_contains(out_p[0], "AFTER_SIGINT", accum, &accum_len, sizeof(accum));

    /* Drain remaining output until HLP_PTY_EXIT */
    int got_exit = 0;
    int32_t pty_exit_code = -1;
    for (;;) {
        if (recv_pty_subframe(out_p[0], &st, fbuf, sizeof(fbuf), &flen) != 0) break;
        if (st == HLP_PTY_EXIT) {
            assert(flen >= 4);
            pty_exit_code = (int32_t)hlp_be32(fbuf);
            got_exit = 1;
            break;
        }
    }
    assert(got_exit == 1);
    assert(pty_exit_code == 42);

    close(in_p[1]);
    close(out_p[0]);
    close(err_p[0]);

    int pst = 0;
    assert(waitpid(pid, &pst, 0) == pid);
    assert(WIFEXITED(pst) && WEXITSTATUS(pst) == 0);
    printf("  [PASS] HLP_MODE_PTY openpty + env + TIOCSWINSZ resize (120x40) + SIGINT + exit_code=42\n");
}

int main(int argc, char **argv) {
    if (argc < 2) {
        fprintf(stderr, "Usage: %s <path-to-posix-helper>\n", argv[0]);
        return 2;
    }
    const char *bin = argv[1];
    printf("Running POSIX helper integration tests against %s\n", bin);
    test_probe_and_errors(bin);
    test_shellcode(bin);
    test_pty_interactive(bin);
    printf("test_posix_helper: ALL PASSED\n");
    return 0;
}
