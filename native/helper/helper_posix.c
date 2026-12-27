#if defined(__APPLE__)
#define _DARWIN_C_SOURCE
#else
#define _GNU_SOURCE
#endif

#include "helper_common.h"

#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <sys/types.h>
#include <sys/wait.h>
#include <termios.h>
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

static int write_all_fd(int fd, const uint8_t *src, size_t len) {
    size_t done = 0;
    while (done < len) {
        ssize_t n = write(fd, src + done, len - done);
        if (n < 0) {
            if (errno == EINTR) continue;
            if (errno == EAGAIN || errno == EWOULDBLOCK) {
                struct pollfd pfd;
                pfd.fd = fd;
                pfd.events = POLLOUT;
                pfd.revents = 0;
                if (poll(&pfd, 1, 200) < 0 && errno != EINTR) {
                    return -1;
                }
                continue;
            }
            return -1;
        }
        done += (size_t)n;
    }
    return 0;
}

static int skip_exact(size_t len) {
    uint8_t scratch[1024];
    size_t rem = len;
    while (rem > 0) {
        size_t chunk = rem > sizeof(scratch) ? sizeof(scratch) : rem;
        if (read_exact(scratch, chunk) != 0) return -1;
        rem -= chunk;
    }
    return 0;
}

static size_t round_up_page(size_t n) {
    long ps = sysconf(_SC_PAGESIZE);
    size_t page = (ps > 0) ? (size_t)ps : 4096u;
    size_t rem = n % page;
    return rem == 0 ? n : (n + (page - rem));
}

static int set_nonblock(int fd) {
    int flags = fcntl(fd, F_GETFL, 0);
    if (flags < 0) return -1;
    return fcntl(fd, F_SETFL, flags | O_NONBLOCK);
}

static int g_sigchld_pipe[2] = {-1, -1};

static void on_sigchld(int sig) {
    (void)sig;
    if (g_sigchld_pipe[1] >= 0) {
        uint8_t b = 1;
        ssize_t ignored = write(g_sigchld_pipe[1], &b, 1);
        (void)ignored;
    }
}

static int pty_send_frame(uint8_t sub_type, const uint8_t *payload, uint32_t len) {
    uint8_t hdr[5];
    hdr[0] = sub_type;
    hlp_write_be32(hdr + 1, len);
    if (write_all_fd(STDOUT_FILENO, hdr, sizeof(hdr)) != 0) {
        return -1;
    }
    if (len > 0 && payload != NULL) {
        if (write_all_fd(STDOUT_FILENO, payload, len) != 0) {
            return -1;
        }
    }
    return 0;
}

static size_t json_escape(const char *src, char *dst, size_t dst_cap) {
    size_t out = 0;
    if (!src) src = "";
    for (size_t i = 0; src[i] != '\0'; i++) {
        unsigned char c = (unsigned char)src[i];
        if (c == '"' || c == '\\') {
            if (out + 2 >= dst_cap) break;
            dst[out++] = '\\';
            dst[out++] = (char)c;
        } else if (c < 0x20) {
            if (out + 6 >= dst_cap) break;
            snprintf(dst + out, dst_cap - out, "\\u%04x", (unsigned)c);
            out += 6;
        } else {
            if (out + 1 >= dst_cap) break;
            dst[out++] = (char)c;
        }
    }
    if (dst_cap > 0) {
        dst[out < dst_cap ? out : dst_cap - 1] = '\0';
    }
    return out;
}

typedef struct {
    char *key;
    char *val;
} pty_env_kv_t;

typedef struct {
    uint16_t cols;
    uint16_t rows;
    char *shell;
    char *cwd;
    char *term;
    pty_env_kv_t *envs;
    uint16_t env_count;
    uint8_t flags;
} pty_open_spec_t;

static void free_pty_open_spec(pty_open_spec_t *spec) {
    if (!spec) return;
    free(spec->shell);
    free(spec->cwd);
    free(spec->term);
    if (spec->envs) {
        for (uint16_t i = 0; i < spec->env_count; i++) {
            free(spec->envs[i].key);
            free(spec->envs[i].val);
        }
        free(spec->envs);
    }
    memset(spec, 0, sizeof(*spec));
}

static int read_u16_str(const uint8_t *buf, size_t len, size_t *off, char **out_str) {
    if (*off + 2 > len) return -1;
    uint16_t slen = hlp_be16(buf + *off);
    *off += 2;
    if (*off + slen > len) return -1;
    char *s = (char *)malloc((size_t)slen + 1u);
    if (!s) return -2;
    if (slen > 0) {
        memcpy(s, buf + *off, slen);
    }
    s[slen] = '\0';
    *off += slen;
    *out_str = s;
    return 0;
}

static int parse_pty_open_spec(const uint8_t *buf, size_t len, pty_open_spec_t *out) {
    memset(out, 0, sizeof(*out));
    size_t off = 0;
    if (len < 12) return -1;
    out->cols = hlp_be16(buf + off); off += 2;
    out->rows = hlp_be16(buf + off); off += 2;
    if (out->cols == 0) out->cols = 80;
    if (out->rows == 0) out->rows = 24;
    if (out->cols > 500) out->cols = 500;
    if (out->rows > 500) out->rows = 500;

    if (read_u16_str(buf, len, &off, &out->shell) != 0) goto fail;
    if (read_u16_str(buf, len, &off, &out->cwd) != 0) goto fail;

    if (off + 2 > len) goto fail;
    out->env_count = hlp_be16(buf + off);
    off += 2;
    if (out->env_count > 256u) goto fail;
    if (out->env_count > 0) {
        out->envs = (pty_env_kv_t *)calloc(out->env_count, sizeof(pty_env_kv_t));
        if (!out->envs) goto fail;
        for (uint16_t i = 0; i < out->env_count; i++) {
            if (read_u16_str(buf, len, &off, &out->envs[i].key) != 0) goto fail;
            if (read_u16_str(buf, len, &off, &out->envs[i].val) != 0) goto fail;
        }
    }

    if (read_u16_str(buf, len, &off, &out->term) != 0) goto fail;
    if (out->term[0] == '\0') {
        free(out->term);
        out->term = strdup("xterm-256color");
        if (!out->term) goto fail;
    }

    if (off < len) {
        out->flags = buf[off++];
    } else {
        out->flags = 0;
    }
    if (out->shell[0] == '\0') {
        free(out->shell);
        const char *env_sh = getenv("SHELL");
        out->shell = strdup((env_sh && env_sh[0] != '\0') ? env_sh : "/bin/sh");
        if (!out->shell) goto fail;
    }
    return 0;

fail:
    free_pty_open_spec(out);
    return -1;
}

static int map_pty_signal(uint8_t sig_num) {
    switch (sig_num) {
        case 2: return SIGINT;
        case 9: return SIGKILL;
        case 15: return SIGTERM;
        case 28: return SIGWINCH;
        default: return 0;
    }
}

static int run_pty_mode(const uint8_t *payload, uint32_t payload_len) {
    pty_open_spec_t spec;
    if (parse_pty_open_spec(payload, payload_len, &spec) != 0) {
        fprintf(stderr, "HLP_ERR:bad_frame:invalid PTY open metadata\n");
        return HLP_EXIT_BAD_FRAME;
    }

    int is_pty = 1;
    int master_fd = -1;
    int slave_fd = -1;
    int pipe_in[2] = {-1, -1};
    int pipe_out[2] = {-1, -1};
    int pipe_err[2] = {-1, -1};

    master_fd = posix_openpt(O_RDWR | O_NOCTTY);
    if (master_fd >= 0) {
        char *slave_name = NULL;
        if (grantpt(master_fd) == 0 && unlockpt(master_fd) == 0 &&
            (slave_name = ptsname(master_fd)) != NULL) {
            slave_fd = open(slave_name, O_RDWR | O_NOCTTY);
        }
        if (slave_fd < 0) {
            close(master_fd);
            master_fd = -1;
        }
    }

    if (master_fd < 0 || slave_fd < 0) {
        if ((spec.flags & HLP_PTY_FLAG_ALLOW_PIPE_FALLBACK) == 0u) {
            fprintf(stderr, "HLP_ERR:pty_open_failed:failed to allocate PTY errno=%d (%s)\n",
                    errno, strerror(errno));
            free_pty_open_spec(&spec);
            return HLP_EXIT_MEM_PROT;
        }
        is_pty = 0;
        if (pipe(pipe_in) != 0 || pipe(pipe_out) != 0 || pipe(pipe_err) != 0) {
            if (pipe_in[0] >= 0) { close(pipe_in[0]); close(pipe_in[1]); }
            if (pipe_out[0] >= 0) { close(pipe_out[0]); close(pipe_out[1]); }
            if (pipe_err[0] >= 0) { close(pipe_err[0]); close(pipe_err[1]); }
            fprintf(stderr, "HLP_ERR:pty_open_failed:failed to allocate fallback pipes errno=%d (%s)\n",
                    errno, strerror(errno));
            free_pty_open_spec(&spec);
            return HLP_EXIT_MEM_PROT;
        }
    }

    if (is_pty) {
        struct winsize ws;
        memset(&ws, 0, sizeof(ws));
        ws.ws_col = spec.cols;
        ws.ws_row = spec.rows;
        (void)ioctl(master_fd, TIOCSWINSZ, &ws);
    }

    if (pipe(g_sigchld_pipe) != 0) {
        if (is_pty) { close(master_fd); close(slave_fd); }
        else {
            close(pipe_in[0]); close(pipe_in[1]);
            close(pipe_out[0]); close(pipe_out[1]);
            close(pipe_err[0]); close(pipe_err[1]);
        }
        free_pty_open_spec(&spec);
        fprintf(stderr, "HLP_ERR:pty_open_failed:sigchld pipe failed\n");
        return HLP_EXIT_MEM_PROT;
    }
    (void)set_nonblock(g_sigchld_pipe[0]);
    (void)set_nonblock(g_sigchld_pipe[1]);

    struct sigaction sa;
    memset(&sa, 0, sizeof(sa));
    sa.sa_handler = on_sigchld;
    sigemptyset(&sa.sa_mask);
    sa.sa_flags = SA_RESTART | SA_NOCLDSTOP;
    (void)sigaction(SIGCHLD, &sa, NULL);
    (void)signal(SIGPIPE, SIG_IGN);

    pid_t child_pid = fork();
    if (child_pid < 0) {
        int saved = errno;
        close(g_sigchld_pipe[0]); close(g_sigchld_pipe[1]);
        g_sigchld_pipe[0] = g_sigchld_pipe[1] = -1;
        if (is_pty) { close(master_fd); close(slave_fd); }
        else {
            close(pipe_in[0]); close(pipe_in[1]);
            close(pipe_out[0]); close(pipe_out[1]);
            close(pipe_err[0]); close(pipe_err[1]);
        }
        free_pty_open_spec(&spec);
        fprintf(stderr, "HLP_ERR:pty_fork_failed:fork failed errno=%d (%s)\n", saved, strerror(saved));
        return HLP_EXIT_MEM_PROT;
    }

    if (child_pid == 0) {
        close(g_sigchld_pipe[0]);
        close(g_sigchld_pipe[1]);
        (void)signal(SIGCHLD, SIG_DFL);
        (void)signal(SIGPIPE, SIG_DFL);
        (void)setsid();

        if (is_pty) {
            close(master_fd);
#ifdef TIOCSCTTY
            (void)ioctl(slave_fd, TIOCSCTTY, 0);
#endif
            (void)dup2(slave_fd, STDIN_FILENO);
            (void)dup2(slave_fd, STDOUT_FILENO);
            (void)dup2(slave_fd, STDERR_FILENO);
            if (slave_fd > STDERR_FILENO) {
                close(slave_fd);
            }
        } else {
            close(pipe_in[1]);
            close(pipe_out[0]);
            close(pipe_err[0]);
            (void)dup2(pipe_in[0], STDIN_FILENO);
            (void)dup2(pipe_out[1], STDOUT_FILENO);
            (void)dup2(pipe_err[1], STDERR_FILENO);
            if (pipe_in[0] > STDERR_FILENO) close(pipe_in[0]);
            if (pipe_out[1] > STDERR_FILENO) close(pipe_out[1]);
            if (pipe_err[1] > STDERR_FILENO) close(pipe_err[1]);
        }

        if (spec.cwd && spec.cwd[0] != '\0') {
            if (chdir(spec.cwd) != 0) {
                /* Best-effort cwd change; keep inherited directory on error. */
            }
        }
        (void)setenv("TERM", spec.term, 1);
        for (uint16_t i = 0; i < spec.env_count; i++) {
            if (spec.envs[i].key && spec.envs[i].key[0] != '\0') {
                (void)setenv(spec.envs[i].key, spec.envs[i].val ? spec.envs[i].val : "", 1);
            }
        }

        char *argv[2];
        argv[0] = spec.shell;
        argv[1] = NULL;
        execvp(spec.shell, argv);
        _exit(127);
    }

    int out_fd = -1;
    int err_fd = -1;
    int in_fd = -1;
    if (is_pty) {
        close(slave_fd);
        in_fd = master_fd;
        out_fd = master_fd;
    } else {
        close(pipe_in[0]);
        close(pipe_out[1]);
        close(pipe_err[1]);
        in_fd = pipe_in[1];
        out_fd = pipe_out[0];
        err_fd = pipe_err[0];
    }
    (void)set_nonblock(out_fd);
    if (err_fd >= 0) (void)set_nonblock(err_fd);
    (void)set_nonblock(STDIN_FILENO);

    {
        char esc_shell[1024];
        json_escape(spec.shell, esc_shell, sizeof(esc_shell));
        char ready_json[1280];
        int jlen = snprintf(
            ready_json,
            sizeof(ready_json),
            "{\"pty_mode\":\"%s\",\"pid\":%ld,\"shell\":\"%s\",\"cols\":%u,\"rows\":%u}",
            is_pty ? "pty" : "pipe",
            (long)child_pid,
            esc_shell,
            (unsigned)spec.cols,
            (unsigned)spec.rows);
        if (jlen < 0) jlen = 0;
        if ((size_t)jlen >= sizeof(ready_json)) jlen = (int)(sizeof(ready_json) - 1);
        (void)pty_send_frame(HLP_PTY_READY, (const uint8_t *)ready_json, (uint32_t)jlen);
    }

    int stdin_open = 1;
    int out_open = 1;
    int err_open = (err_fd >= 0) ? 1 : 0;
    int child_exited = 0;
    int child_status = 0;

    uint8_t frame_hdr[5];
    size_t frame_hdr_got = 0;
    uint8_t frame_type = 0;
    uint32_t frame_len = 0;
    uint8_t *frame_buf = NULL;
    size_t frame_got = 0;
    size_t frame_cap = 0;

    for (;;) {
        if (child_exited && !out_open && !err_open) {
            break;
        }
        struct pollfd pfds[4];
        int nfds = 0;
        int idx_in = -1, idx_out = -1, idx_err = -1, idx_sig = -1;

        if (stdin_open && !child_exited) {
            idx_in = nfds;
            pfds[nfds].fd = STDIN_FILENO;
            pfds[nfds].events = POLLIN;
            pfds[nfds].revents = 0;
            nfds++;
        }
        if (out_open) {
            idx_out = nfds;
            pfds[nfds].fd = out_fd;
            pfds[nfds].events = POLLIN;
            pfds[nfds].revents = 0;
            nfds++;
        }
        if (err_open) {
            idx_err = nfds;
            pfds[nfds].fd = err_fd;
            pfds[nfds].events = POLLIN;
            pfds[nfds].revents = 0;
            nfds++;
        }
        if (!child_exited) {
            idx_sig = nfds;
            pfds[nfds].fd = g_sigchld_pipe[0];
            pfds[nfds].events = POLLIN;
            pfds[nfds].revents = 0;
            nfds++;
        }

        if (nfds == 0) break;
        int pr = poll(pfds, (nfds_t)nfds, child_exited ? 50 : 200);
        if (pr < 0) {
            if (errno == EINTR) continue;
            break;
        }

        if (idx_sig >= 0 && (pfds[idx_sig].revents & POLLIN) != 0) {
            uint8_t drain[32];
            while (read(g_sigchld_pipe[0], drain, sizeof(drain)) > 0) {}
        }

        if (!child_exited) {
            pid_t wp = waitpid(child_pid, &child_status, WNOHANG);
            if (wp == child_pid) {
                child_exited = 1;
            }
        }

        if (idx_out >= 0 && (pfds[idx_out].revents & (POLLIN | POLLHUP | POLLERR)) != 0) {
            uint8_t buf[16384];
            for (;;) {
                ssize_t n = read(out_fd, buf, sizeof(buf));
                if (n > 0) {
                    if (pty_send_frame(HLP_PTY_OUTPUT, buf, (uint32_t)n) != 0) {
                        out_open = 0;
                        break;
                    }
                } else if (n == 0) {
                    out_open = 0;
                    break;
                } else {
                    if (errno == EINTR) continue;
                    if (errno == EAGAIN || errno == EWOULDBLOCK) break;
                    out_open = 0;
                    break;
                }
            }
        }

        if (idx_err >= 0 && (pfds[idx_err].revents & (POLLIN | POLLHUP | POLLERR)) != 0) {
            uint8_t buf[16384];
            for (;;) {
                ssize_t n = read(err_fd, buf, sizeof(buf));
                if (n > 0) {
                    if (pty_send_frame(HLP_PTY_OUTPUT, buf, (uint32_t)n) != 0) {
                        err_open = 0;
                        break;
                    }
                } else if (n == 0) {
                    err_open = 0;
                    break;
                } else {
                    if (errno == EINTR) continue;
                    if (errno == EAGAIN || errno == EWOULDBLOCK) break;
                    err_open = 0;
                    break;
                }
            }
        }

        if (idx_in >= 0 && (pfds[idx_in].revents & (POLLIN | POLLHUP | POLLERR)) != 0) {
            for (;;) {
                if (frame_hdr_got < sizeof(frame_hdr)) {
                    ssize_t n = read(STDIN_FILENO, frame_hdr + frame_hdr_got, sizeof(frame_hdr) - frame_hdr_got);
                    if (n > 0) {
                        frame_hdr_got += (size_t)n;
                        if (frame_hdr_got == sizeof(frame_hdr)) {
                            frame_type = frame_hdr[0];
                            frame_len = hlp_be32(frame_hdr + 1);
                            frame_got = 0;
                            if (frame_len > 1024u * 1024u) {
                                stdin_open = 0;
                                break;
                            }
                            if (frame_len > frame_cap) {
                                uint8_t *nb = (uint8_t *)realloc(frame_buf, frame_len);
                                if (!nb) {
                                    stdin_open = 0;
                                    break;
                                }
                                frame_buf = nb;
                                frame_cap = frame_len;
                            }
                        }
                    } else if (n == 0) {
                        stdin_open = 0;
                        break;
                    } else {
                        if (errno == EINTR) continue;
                        if (errno == EAGAIN || errno == EWOULDBLOCK) break;
                        stdin_open = 0;
                        break;
                    }
                }

                if (frame_hdr_got == sizeof(frame_hdr)) {
                    if (frame_got < frame_len) {
                        ssize_t n = read(STDIN_FILENO, frame_buf + frame_got, frame_len - frame_got);
                        if (n > 0) {
                            frame_got += (size_t)n;
                        } else if (n == 0) {
                            stdin_open = 0;
                            break;
                        } else {
                            if (errno == EINTR) continue;
                            if (errno == EAGAIN || errno == EWOULDBLOCK) break;
                            stdin_open = 0;
                            break;
                        }
                    }
                    if (frame_got == frame_len) {
                        if (frame_type == HLP_PTY_INPUT && frame_len > 0) {
                            (void)write_all_fd(in_fd, frame_buf, frame_len);
                        } else if (frame_type == HLP_PTY_RESIZE && frame_len >= 4) {
                            uint16_t ncols = hlp_be16(frame_buf);
                            uint16_t nrows = hlp_be16(frame_buf + 2);
                            if (ncols > 0 && nrows > 0 && is_pty) {
                                struct winsize ws;
                                memset(&ws, 0, sizeof(ws));
                                ws.ws_col = ncols;
                                ws.ws_row = nrows;
                                (void)ioctl(master_fd, TIOCSWINSZ, &ws);
                            }
                        } else if (frame_type == HLP_PTY_SIGNAL && frame_len >= 1) {
                            int sig = map_pty_signal(frame_buf[0]);
                            if (sig != 0) {
                                int delivered = 0;
                                if (is_pty && master_fd >= 0) {
                                    pid_t fg_pgid = tcgetpgrp(master_fd);
                                    if (fg_pgid > 0 && kill(-fg_pgid, sig) == 0) {
                                        delivered = 1;
                                    }
                                }
                                if (!delivered) {
                                    if (kill(-child_pid, sig) != 0) {
                                        (void)kill(child_pid, sig);
                                    }
                                }
                            }
                        }
                        frame_hdr_got = 0;
                        frame_got = 0;
                    }
                }
            }

            if (!stdin_open && !child_exited) {
                if (kill(-child_pid, SIGTERM) != 0) {
                    (void)kill(child_pid, SIGTERM);
                }
                for (int tries = 0; tries < 20; tries++) {
                    pid_t wp = waitpid(child_pid, &child_status, WNOHANG);
                    if (wp == child_pid) {
                        child_exited = 1;
                        break;
                    }
                    usleep(25000);
                }
                if (!child_exited) {
                    if (kill(-child_pid, SIGKILL) != 0) {
                        (void)kill(child_pid, SIGKILL);
                    }
                    if (waitpid(child_pid, &child_status, 0) == child_pid) {
                        child_exited = 1;
                    }
                }
            }
        }
    }

    int32_t exit_code = 0;
    if (child_exited) {
        if (WIFEXITED(child_status)) {
            exit_code = (int32_t)WEXITSTATUS(child_status);
        } else if (WIFSIGNALED(child_status)) {
            exit_code = (int32_t)(128 + WTERMSIG(child_status));
        }
    }
    uint8_t exit_payload[4];
    hlp_write_be32(exit_payload, (uint32_t)exit_code);
    (void)pty_send_frame(HLP_PTY_EXIT, exit_payload, sizeof(exit_payload));

    free(frame_buf);
    free_pty_open_spec(&spec);
    if (is_pty) {
        if (master_fd >= 0) close(master_fd);
    } else {
        if (in_fd >= 0) close(in_fd);
        if (out_fd >= 0) close(out_fd);
        if (err_fd >= 0) close(err_fd);
    }
    if (g_sigchld_pipe[0] >= 0) close(g_sigchld_pipe[0]);
    if (g_sigchld_pipe[1] >= 0) close(g_sigchld_pipe[1]);
    g_sigchld_pipe[0] = g_sigchld_pipe[1] = -1;
    return 0;
}

typedef long (*sc_fn_t)(void *, size_t);

int main(void) {
    /* Put helper in its own process group for deterministic group kill on timeout. */
    (void)setpgid(0, 0);

    uint8_t hbuf[HLP_HEADER_SIZE];
    if (read_exact(hbuf, sizeof(hbuf)) != 0) {
        fprintf(stderr, "HLP_ERR:bad_frame:truncated stdin header\n");
        return HLP_EXIT_BAD_FRAME;
    }

    hlp_header_t hdr;
    int prc = hlp_parse_header(hbuf, &hdr);
    if (prc != 0) {
        fprintf(stderr, "HLP_ERR:bad_frame:invalid helper header (%d)\n", prc);
        return HLP_EXIT_BAD_FRAME;
    }

    if (hdr.version == HLP_VERSION_2) {
        uint8_t ext_buf[HLP_V2_EXT_SIZE];
        if (read_exact(ext_buf, sizeof(ext_buf)) != 0) {
            fprintf(stderr, "HLP_ERR:bad_frame:truncated v2 extension header\n");
            return HLP_EXIT_BAD_FRAME;
        }
        int erc = hlp_parse_v2_ext(ext_buf, &hdr);
        if (erc != 0) {
            fprintf(stderr, "HLP_ERR:bad_frame:invalid v2 extension header (%d)\n", erc);
            return HLP_EXIT_BAD_FRAME;
        }
    }

    if (hdr.mode == HLP_MODE_PROBE) {
        fprintf(stdout, "HELPER_OK platform=%s pid=%ld\n", detect_platform(), (long)getpid());
        fflush(stdout);
        return 0;
    }

    if (hdr.mode == HLP_MODE_PE || hdr.mode == HLP_MODE_BOF || hdr.mode == HLP_MODE_PRIV_BROKER) {
        fprintf(stderr, "HLP_ERR:unsupported_platform:Windows mode %u requires Windows target\n", (unsigned)hdr.mode);
        fflush(stderr);
        return HLP_EXIT_UNSUPPORTED;
    }

    if (hdr.mode != HLP_MODE_SHELLCODE && hdr.mode != HLP_MODE_PTY) {
        fprintf(stderr, "HLP_ERR:bad_frame:unsupported mode %u\n", (unsigned)hdr.mode);
        return HLP_EXIT_BAD_FRAME;
    }

    if (hdr.payload_len == 0) {
        fprintf(stderr, "HLP_ERR:invalid_payload:payload_len=0\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }

    uint8_t *payload = (uint8_t *)malloc(hdr.payload_len);
    if (!payload) {
        fprintf(stderr, "HLP_ERR:oom:failed to allocate payload buffer\n");
        return HLP_EXIT_MEM_PROT;
    }
    if (read_exact(payload, hdr.payload_len) != 0) {
        free(payload);
        fprintf(stderr, "HLP_ERR:bad_frame:truncated payload\n");
        return HLP_EXIT_BAD_FRAME;
    }

    uint8_t *arg_buf = NULL;
    if (hdr.arg_len > 0) {
        arg_buf = (uint8_t *)calloc(1, hdr.arg_len + 1);
        if (!arg_buf) {
            free(payload);
            fprintf(stderr, "HLP_ERR:oom:failed to allocate arg buffer\n");
            return HLP_EXIT_MEM_PROT;
        }
        if (read_exact(arg_buf, hdr.arg_len) != 0) {
            free(arg_buf);
            free(payload);
            fprintf(stderr, "HLP_ERR:bad_frame:truncated argument bytes\n");
            return HLP_EXIT_BAD_FRAME;
        }
    }

    if (hdr.version == HLP_VERSION_2) {
        size_t tail = (size_t)hdr.cmdline_len + (size_t)hdr.bof_entry_len + (size_t)hdr.bof_args_len;
        if (tail > 0 && skip_exact(tail) != 0) {
            free(arg_buf);
            free(payload);
            fprintf(stderr, "HLP_ERR:bad_frame:truncated v2 trailing fields\n");
            return HLP_EXIT_BAD_FRAME;
        }
    }

    if (hdr.mode == HLP_MODE_PTY) {
        free(arg_buf);
        int pty_rc = run_pty_mode(payload, hdr.payload_len);
        free(payload);
        return pty_rc;
    }

    if (hdr.entry_offset >= hdr.payload_len) {
        free(arg_buf);
        free(payload);
        fprintf(stderr, "HLP_ERR:invalid_payload:payload_len=%u entry_offset=%u out of bounds\n",
                (unsigned)hdr.payload_len, (unsigned)hdr.entry_offset);
        return HLP_EXIT_BAD_PAYLOAD;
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
        fprintf(stderr, "HLP_ERR:mem_protect:mmap/mprotect RX failed errno=%d (%s)\n", errno, strerror(errno));
        free(arg_buf);
        free(payload);
        return HLP_EXIT_MEM_PROT;
    }
#else
    if ((hdr.sec_flags & HLP_SEC_ALLOW_RWX) != 0u) {
        mem = mmap(NULL, alloc_size, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANON, -1, 0);
        if (mem == MAP_FAILED) {
            fprintf(stderr, "HLP_ERR:mem_protect:mmap RWX failed errno=%d (%s)\n", errno, strerror(errno));
            free(arg_buf);
            free(payload);
            return HLP_EXIT_MEM_PROT;
        }
        memcpy(mem, payload, hdr.payload_len);
        __builtin___clear_cache((char *)mem, (char *)mem + hdr.payload_len);
#if defined(__APPLE__)
        sys_icache_invalidate(mem, hdr.payload_len);
#endif
    } else {
        mem = mmap(NULL, alloc_size, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANON, -1, 0);
        if (mem == MAP_FAILED) {
            fprintf(stderr, "HLP_ERR:mem_protect:mmap RW failed errno=%d (%s)\n", errno, strerror(errno));
            free(arg_buf);
            free(payload);
            return HLP_EXIT_MEM_PROT;
        }
        memcpy(mem, payload, hdr.payload_len);
        __builtin___clear_cache((char *)mem, (char *)mem + hdr.payload_len);
#if defined(__APPLE__)
        sys_icache_invalidate(mem, hdr.payload_len);
#endif
        if (mprotect(mem, alloc_size, PROT_READ | PROT_EXEC) != 0) {
            fprintf(stderr, "HLP_ERR:mem_protect:mprotect RX failed errno=%d (%s)\n", errno, strerror(errno));
            munmap(mem, alloc_size);
            free(arg_buf);
            free(payload);
            return HLP_EXIT_MEM_PROT;
        }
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
