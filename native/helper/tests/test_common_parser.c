#include "../helper_common.h"

#include <assert.h>
#include <stdio.h>
#include <string.h>

static void build_v1(uint8_t *buf, uint8_t mode, uint16_t flags, uint32_t entry_off, uint32_t payload_len, uint32_t arg_len) {
    memset(buf, 0, HLP_HEADER_SIZE);
    buf[0] = HLP_MAGIC_0;
    buf[1] = HLP_MAGIC_1;
    buf[2] = HLP_MAGIC_2;
    buf[3] = HLP_MAGIC_3;
    buf[4] = HLP_VERSION;
    buf[5] = mode;
    hlp_write_be16(buf + 6, flags);
    hlp_write_be32(buf + 8, entry_off);
    hlp_write_be32(buf + 12, payload_len);
    hlp_write_be32(buf + 16, arg_len);
}

static void build_v2(uint8_t *buf, uint8_t mode, uint16_t flags, uint32_t entry_off,
                     uint32_t payload_len, uint32_t arg_len,
                     uint32_t bof_entry_len, uint32_t bof_args_len, uint32_t cmdline_len, uint32_t sec_flags) {
    build_v1(buf, mode, flags, entry_off, payload_len, arg_len);
    buf[4] = HLP_VERSION_2;
    hlp_write_be32(buf + 20, bof_entry_len);
    hlp_write_be32(buf + 24, bof_args_len);
    hlp_write_be32(buf + 28, cmdline_len);
    hlp_write_be32(buf + 32, sec_flags);
}

int main(void) {
    uint8_t b1[HLP_HEADER_SIZE];
    hlp_header_t hdr;

    build_v1(b1, HLP_MODE_PE, HLP_FLAG_IS_DLL | HLP_FLAG_HAS_EXPORT, 0x10u, 4096u, 12u);
    assert(hlp_parse_header(b1, &hdr) == 0);
    assert(hdr.version == 1u);
    assert(hdr.mode == HLP_MODE_PE);
    assert(hdr.flags == (HLP_FLAG_IS_DLL | HLP_FLAG_HAS_EXPORT));
    assert(hdr.entry_offset == 0x10u);
    assert(hdr.payload_len == 4096u);
    assert(hdr.arg_len == 12u);
    assert(hdr.bof_entry_len == 0u);
    assert(hdr.bof_args_len == 0u);
    assert(hdr.cmdline_len == 0u);
    assert((hdr.sec_flags & HLP_SEC_STRICT_WX) != 0u);

    /* Bad magic */
    b1[0] = 'X';
    assert(hlp_parse_header(b1, &hdr) == -1);

    /* Unsupported version */
    build_v1(b1, HLP_MODE_PROBE, 0, 0, 0, 0);
    b1[4] = 3u;
    assert(hlp_parse_header(b1, &hdr) == -2);

    /* Oversized payload */
    build_v1(b1, HLP_MODE_PE, 0, 0, HLP_MAX_PAYLOAD_LEN + 1u, 0);
    assert(hlp_parse_header(b1, &hdr) == -3);

    /* RTHP v2 default strict W^X */
    uint8_t b2[HLP_V2_HEADER_SIZE];
    build_v2(b2, HLP_MODE_BOF, 0, 0, 1024u, 0u, 2u, 64u, 16u, 0u);
    assert(hlp_parse_header_buf(b2, sizeof(b2), &hdr) == 0);
    assert(hdr.version == 2u);
    assert(hdr.mode == HLP_MODE_BOF);
    assert(hdr.bof_entry_len == 2u);
    assert(hdr.bof_args_len == 64u);
    assert(hdr.cmdline_len == 16u);
    assert((hdr.sec_flags & HLP_SEC_STRICT_WX) != 0u);
    assert((hdr.sec_flags & HLP_SEC_ALLOW_RWX) == 0u);

    /* RTHP v2 allow RWX */
    build_v2(b2, HLP_MODE_PE, 0, 0, 2048u, 4u, 0u, 0u, 32u, HLP_SEC_ALLOW_RWX);
    assert(hlp_parse_header_buf(b2, sizeof(b2), &hdr) == 0);
    assert((hdr.sec_flags & HLP_SEC_ALLOW_RWX) != 0u);

    /* RTHP v2 truncated buffer */
    assert(hlp_parse_header_buf(b2, HLP_HEADER_SIZE, &hdr) == -1);

    /* RTHP v2 oversized bof_entry_len */
    build_v2(b2, HLP_MODE_BOF, 0, 0, 1024u, 0u, HLP_MAX_BOF_ENTRY_LEN + 1u, 0u, 0u, 0u);
    assert(hlp_parse_header_buf(b2, sizeof(b2), &hdr) == -3);

    printf("test_common_parser: ALL PASSED\n");
    return 0;
}
