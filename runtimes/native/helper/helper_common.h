#ifndef RT_HELPER_COMMON_H
#define RT_HELPER_COMMON_H

#include <stdint.h>
#include <stddef.h>

#define HLP_MAGIC_0 'R'
#define HLP_MAGIC_1 'T'
#define HLP_MAGIC_2 'H'
#define HLP_MAGIC_3 'P'
#define HLP_VERSION   1u
#define HLP_VERSION_2 2u
#define HLP_HEADER_SIZE    20u
#define HLP_V2_EXT_SIZE    16u
#define HLP_V2_HEADER_SIZE (HLP_HEADER_SIZE + HLP_V2_EXT_SIZE)

#define HLP_MODE_PROBE       1u
#define HLP_MODE_SHELLCODE   2u
#define HLP_MODE_PE          3u
#define HLP_MODE_BOF         4u
#define HLP_MODE_PTY         5u
#define HLP_MODE_PRIV_BROKER 6u

#define HLP_FLAG_IS_DLL     0x0001u
#define HLP_FLAG_HAS_EXPORT 0x0002u

#define HLP_SEC_STRICT_WX 0x00000001u
#define HLP_SEC_ALLOW_RWX 0x00000002u

#define HLP_PTY_READY  0x00u
#define HLP_PTY_INPUT  0x01u
#define HLP_PTY_OUTPUT 0x01u
#define HLP_PTY_RESIZE 0x02u
#define HLP_PTY_EXIT   0x02u
#define HLP_PTY_SIGNAL 0x03u

#define HLP_PTY_FLAG_ALLOW_PIPE_FALLBACK 0x01u

#define HLP_BROKER_REQ_ELEVATE   0x01u
#define HLP_BROKER_REQ_STATUS    0x02u
#define HLP_BROKER_REQ_EXEC      0x03u
#define HLP_BROKER_REQ_UNELEVATE 0x04u
#define HLP_BROKER_REQ_SHUTDOWN  0x05u
#define HLP_BROKER_RESP_BIT      0x80u

#define HLP_MAX_PAYLOAD_LEN   (16u * 1024u * 1024u)
#define HLP_MAX_ARG_LEN       (64u * 1024u)
#define HLP_MAX_BOF_ENTRY_LEN 1024u
#define HLP_MAX_BOF_ARGS_LEN  (1024u * 1024u)

#define HLP_EXIT_UNSUPPORTED 64
#define HLP_EXIT_BAD_FRAME   65
#define HLP_EXIT_BAD_PAYLOAD 66
#define HLP_EXIT_MEM_PROT    67
#define HLP_EXIT_PE_IMPORT   68
#define HLP_EXIT_ARCH        69
#define HLP_EXIT_BOF_ERROR   70

typedef struct {
    uint8_t version;
    uint8_t mode;
    uint16_t flags;
    uint32_t entry_offset;
    uint32_t payload_len;
    uint32_t arg_len;
    uint32_t bof_entry_len;
    uint32_t bof_args_len;
    uint32_t cmdline_len;
    uint32_t sec_flags;
} hlp_header_t;

static inline uint16_t hlp_be16(const uint8_t *p) {
    return (uint16_t)(((uint16_t)p[0] << 8) | (uint16_t)p[1]);
}

static inline uint32_t hlp_be32(const uint8_t *p) {
    return ((uint32_t)p[0] << 24) |
           ((uint32_t)p[1] << 16) |
           ((uint32_t)p[2] << 8)  |
           ((uint32_t)p[3]);
}

static inline void hlp_write_be16(uint8_t *p, uint16_t v) {
    p[0] = (uint8_t)((v >> 8) & 0xffu);
    p[1] = (uint8_t)(v & 0xffu);
}

static inline void hlp_write_be32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)((v >> 24) & 0xffu);
    p[1] = (uint8_t)((v >> 16) & 0xffu);
    p[2] = (uint8_t)((v >> 8) & 0xffu);
    p[3] = (uint8_t)(v & 0xffu);
}

static inline int hlp_parse_header(const uint8_t *buf, hlp_header_t *out) {
    if (!buf || !out) {
        return -1;
    }
    if (buf[0] != HLP_MAGIC_0 || buf[1] != HLP_MAGIC_1 ||
        buf[2] != HLP_MAGIC_2 || buf[3] != HLP_MAGIC_3) {
        return -1;
    }
    out->version = buf[4];
    out->mode = buf[5];
    out->flags = hlp_be16(buf + 6);
    out->entry_offset = hlp_be32(buf + 8);
    out->payload_len = hlp_be32(buf + 12);
    out->arg_len = hlp_be32(buf + 16);
    out->bof_entry_len = 0u;
    out->bof_args_len = 0u;
    out->cmdline_len = 0u;
    out->sec_flags = HLP_SEC_STRICT_WX;
    if (out->version != HLP_VERSION && out->version != HLP_VERSION_2) {
        return -2;
    }
    if (out->payload_len > HLP_MAX_PAYLOAD_LEN || out->arg_len > HLP_MAX_ARG_LEN) {
        return -3;
    }
    return 0;
}

static inline int hlp_parse_v2_ext(const uint8_t *ext, hlp_header_t *out) {
    if (!ext || !out) {
        return -1;
    }
    out->bof_entry_len = hlp_be32(ext + 0);
    out->bof_args_len = hlp_be32(ext + 4);
    out->cmdline_len = hlp_be32(ext + 8);
    out->sec_flags = hlp_be32(ext + 12);
    if (out->bof_entry_len > HLP_MAX_BOF_ENTRY_LEN ||
        out->bof_args_len > HLP_MAX_BOF_ARGS_LEN ||
        out->cmdline_len > HLP_MAX_ARG_LEN) {
        return -3;
    }
    if ((out->sec_flags & HLP_SEC_ALLOW_RWX) == 0u) {
        out->sec_flags |= HLP_SEC_STRICT_WX;
    }
    return 0;
}

static inline int hlp_parse_header_buf(const uint8_t *buf, size_t len, hlp_header_t *out) {
    if (len < HLP_HEADER_SIZE) {
        return -1;
    }
    int rc = hlp_parse_header(buf, out);
    if (rc != 0) {
        return rc;
    }
    if (out->version == HLP_VERSION_2) {
        if (len < HLP_V2_HEADER_SIZE) {
            return -1;
        }
        return hlp_parse_v2_ext(buf + HLP_HEADER_SIZE, out);
    }
    return 0;
}

#endif
