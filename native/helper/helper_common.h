#ifndef NOONE_HELPER_COMMON_H
#define NOONE_HELPER_COMMON_H

#include <stdint.h>
#include <stddef.h>

#define NNHP_MAGIC_0 'N'
#define NNHP_MAGIC_1 'N'
#define NNHP_MAGIC_2 'H'
#define NNHP_MAGIC_3 'P'
#define NNHP_VERSION 1u
#define NNHP_HEADER_SIZE 20u

#define NNHP_MODE_PROBE     1u
#define NNHP_MODE_SHELLCODE 2u
#define NNHP_MODE_PE        3u

#define NNHP_FLAG_IS_DLL     0x0001u
#define NNHP_FLAG_HAS_EXPORT 0x0002u

#define NNHP_MAX_PAYLOAD_LEN (16u * 1024u * 1024u)
#define NNHP_MAX_ARG_LEN     (64u * 1024u)

#define NNHP_EXIT_UNSUPPORTED 64
#define NNHP_EXIT_BAD_FRAME   65
#define NNHP_EXIT_BAD_PAYLOAD 66
#define NNHP_EXIT_MEM_PROT    67
#define NNHP_EXIT_PE_IMPORT   68

typedef struct {
    uint8_t version;
    uint8_t mode;
    uint16_t flags;
    uint32_t entry_offset;
    uint32_t payload_len;
    uint32_t arg_len;
} nnhp_header_t;

static inline uint16_t nnhp_be16(const uint8_t *p) {
    return (uint16_t)(((uint16_t)p[0] << 8) | (uint16_t)p[1]);
}

static inline uint32_t nnhp_be32(const uint8_t *p) {
    return ((uint32_t)p[0] << 24) |
           ((uint32_t)p[1] << 16) |
           ((uint32_t)p[2] << 8)  |
           ((uint32_t)p[3]);
}

static inline int nnhp_parse_header(const uint8_t *buf, nnhp_header_t *out) {
    if (buf[0] != NNHP_MAGIC_0 || buf[1] != NNHP_MAGIC_1 ||
        buf[2] != NNHP_MAGIC_2 || buf[3] != NNHP_MAGIC_3) {
        return -1;
    }
    out->version = buf[4];
    out->mode = buf[5];
    out->flags = nnhp_be16(buf + 6);
    out->entry_offset = nnhp_be32(buf + 8);
    out->payload_len = nnhp_be32(buf + 12);
    out->arg_len = nnhp_be32(buf + 16);
    if (out->version != NNHP_VERSION) {
        return -2;
    }
    if (out->payload_len > NNHP_MAX_PAYLOAD_LEN || out->arg_len > NNHP_MAX_ARG_LEN) {
        return -3;
    }
    return 0;
}

#endif
