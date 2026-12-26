#ifndef RT_HELPER_COMMON_H
#define RT_HELPER_COMMON_H

#include <stdint.h>
#include <stddef.h>

#define HLP_MAGIC_0 'R'
#define HLP_MAGIC_1 'T'
#define HLP_MAGIC_2 'H'
#define HLP_MAGIC_3 'P'
#define HLP_VERSION 1u
#define HLP_HEADER_SIZE 20u

#define HLP_MODE_PROBE     1u
#define HLP_MODE_SHELLCODE 2u
#define HLP_MODE_PE        3u

#define HLP_FLAG_IS_DLL     0x0001u
#define HLP_FLAG_HAS_EXPORT 0x0002u

#define HLP_MAX_PAYLOAD_LEN (16u * 1024u * 1024u)
#define HLP_MAX_ARG_LEN     (64u * 1024u)

#define HLP_EXIT_UNSUPPORTED 64
#define HLP_EXIT_BAD_FRAME   65
#define HLP_EXIT_BAD_PAYLOAD 66
#define HLP_EXIT_MEM_PROT    67
#define HLP_EXIT_PE_IMPORT   68

typedef struct {
    uint8_t version;
    uint8_t mode;
    uint16_t flags;
    uint32_t entry_offset;
    uint32_t payload_len;
    uint32_t arg_len;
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

static inline int hlp_parse_header(const uint8_t *buf, hlp_header_t *out) {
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
    if (out->version != HLP_VERSION) {
        return -2;
    }
    if (out->payload_len > HLP_MAX_PAYLOAD_LEN || out->arg_len > HLP_MAX_ARG_LEN) {
        return -3;
    }
    return 0;
}

#endif
