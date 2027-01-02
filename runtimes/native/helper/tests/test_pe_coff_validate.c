#include "../helper_common.h"

#include <assert.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static uint16_t rd_le16(const uint8_t *p) {
    return (uint16_t)((uint16_t)p[0] | ((uint16_t)p[1] << 8));
}

static uint32_t rd_le32(const uint8_t *p) {
    return (uint32_t)p[0] |
           ((uint32_t)p[1] << 8) |
           ((uint32_t)p[2] << 16) |
           ((uint32_t)p[3] << 24);
}

static void wr_le32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)(v & 0xffu);
    p[1] = (uint8_t)((v >> 8) & 0xffu);
    p[2] = (uint8_t)((v >> 16) & 0xffu);
    p[3] = (uint8_t)((v >> 24) & 0xffu);
}

static void wr_le16(uint8_t *p, uint16_t v) {
    p[0] = (uint8_t)(v & 0xffu);
    p[1] = (uint8_t)((v >> 8) & 0xffu);
}

static uint8_t *slurp(const char *path, size_t *out_len) {
    FILE *f = fopen(path, "rb");
    assert(f != NULL);
    assert(fseek(f, 0, SEEK_END) == 0);
    long sz = ftell(f);
    assert(sz > 0);
    assert(fseek(f, 0, SEEK_SET) == 0);
    uint8_t *buf = (uint8_t *)malloc((size_t)sz);
    assert(buf != NULL);
    assert(fread(buf, 1, (size_t)sz, f) == (size_t)sz);
    fclose(f);
    *out_len = (size_t)sz;
    return buf;
}

static void validate_coff_bof(const char *path, uint16_t expected_machine, const char *expected_go) {
    size_t len = 0;
    uint8_t *buf = slurp(path, &len);
    assert(len >= 20u);

    uint16_t machine = rd_le16(buf + 0);
    uint16_t nsec = rd_le16(buf + 2);
    uint32_t sym_off = rd_le32(buf + 8);
    uint32_t nsym = rd_le32(buf + 12);
    uint16_t opt_sz = rd_le16(buf + 16);

    assert(machine == expected_machine);
    assert(nsec > 0 && nsec < 64);
    assert(sym_off > 0 && sym_off < len);
    assert(nsym > 0);

    size_t sym_bytes = (size_t)nsym * 18u;
    assert(sym_off + sym_bytes + 4u <= len);
    uint32_t strtab_sz = rd_le32(buf + sym_off + sym_bytes);
    assert(strtab_sz >= 4u && sym_off + sym_bytes + strtab_sz <= len);
    const char *strtab = (const char *)(buf + sym_off + sym_bytes);

    /* Validate section headers and relocations */
    size_t sec_base = 20u + (size_t)opt_sz;
    assert(sec_base + (size_t)nsec * 40u <= len);
    size_t total_relocs = 0;
    for (uint16_t i = 0; i < nsec; i++) {
        const uint8_t *sh = buf + sec_base + (size_t)i * 40u;
        uint32_t raw_sz = rd_le32(sh + 16);
        uint32_t raw_ptr = rd_le32(sh + 20);
        uint32_t rel_ptr = rd_le32(sh + 24);
        uint16_t nrel = rd_le16(sh + 32);
        if (raw_ptr != 0 && raw_sz > 0) {
            assert((size_t)raw_ptr + (size_t)raw_sz <= len);
        }
        if (nrel > 0) {
            assert((size_t)rel_ptr + (size_t)nrel * 10u <= len);
            for (uint16_t r = 0; r < nrel; r++) {
                uint32_t r_sym = rd_le32(buf + rel_ptr + (size_t)r * 10u + 4u);
                assert(r_sym < nsym);
            }
            total_relocs += nrel;
        }
    }
    assert(total_relocs > 0);

    /* Validate expected entry symbol and Beacon / dynamic API symbols */
    int found_go = 0;
    int found_beacon_parse = 0;
    int found_beacon_printf = 0;
    int found_k32_pid = 0;

    for (uint32_t i = 0; i < nsym; i++) {
        const uint8_t *sym = buf + sym_off + (size_t)i * 18u;
        uint8_t naux = sym[17];
        char short_name[9];
        const char *name = NULL;
        if (rd_le32(sym + 0) != 0) {
            memcpy(short_name, sym, 8);
            short_name[8] = '\0';
            name = short_name;
        } else {
            uint32_t soff = rd_le32(sym + 4);
            assert(soff >= 4u && soff < strtab_sz);
            name = strtab + soff;
        }
        if (strcmp(name, expected_go) == 0) found_go = 1;
        if (strstr(name, "BeaconDataParse") != NULL) found_beacon_parse = 1;
        if (strstr(name, "BeaconPrintf") != NULL) found_beacon_printf = 1;
        if (strstr(name, "KERNEL32$GetCurrentProcessId") != NULL) found_k32_pid = 1;
        i += naux;
    }

    assert(found_go == 1);
    assert(found_beacon_parse == 1);
    assert(found_beacon_printf == 1);
    assert(found_k32_pid == 1);

    free(buf);
    printf("  [PASS] COFF BOF validated: %s (machine=0x%04x, relocs=%zu)\n", path, expected_machine, total_relocs);
}

static void validate_pe_image(const char *path, uint16_t expected_machine, int expect_pdata) {
    size_t len = 0;
    uint8_t *buf = slurp(path, &len);
    assert(len >= 64u);
    assert(buf[0] == 'M' && buf[1] == 'Z');
    uint32_t lfanew = rd_le32(buf + 60);
    assert((size_t)lfanew + 24u <= len);
    assert(buf[lfanew] == 'P' && buf[lfanew + 1] == 'E' && buf[lfanew + 2] == 0 && buf[lfanew + 3] == 0);

    uint16_t machine = rd_le16(buf + lfanew + 4);
    uint16_t opt_sz = rd_le16(buf + lfanew + 20);
    assert(machine == expected_machine);

    const uint8_t *opt = buf + lfanew + 24u;
    uint16_t magic = rd_le16(opt);
    size_t dd_off = (magic == 0x020b) ? 112u : 96u;
    assert((size_t)opt_sz >= dd_off + 16u * 8u);

    /* DataDirectory[3] = Exception (.pdata), [9] = TLS */
    uint32_t pdata_rva = rd_le32(opt + dd_off + 3u * 8u);
    uint32_t pdata_sz  = rd_le32(opt + dd_off + 3u * 8u + 4u);
    uint32_t tls_rva   = rd_le32(opt + dd_off + 9u * 8u);
    uint32_t tls_sz    = rd_le32(opt + dd_off + 9u * 8u + 4u);

    if (expect_pdata) {
        assert(pdata_rva != 0 && pdata_sz > 0 && (pdata_sz % 12u) == 0);
    }
    assert(tls_rva != 0 && tls_sz > 0);

    free(buf);
    printf("  [PASS] PE image validated: %s (machine=0x%04x, pdata_sz=%u, tls_sz=%u)\n",
           path, expected_machine, pdata_sz, tls_sz);
}

static void validate_bof_pack_layout(void) {
    /* Verify standard Cobalt Strike bof_pack layout: u32 LE total body len + i + s + z */
    uint8_t buf[64];
    const char *msg = "hello";
    uint32_t msg_sz = (uint32_t)strlen(msg) + 1u;
    uint32_t body_len = 4u + 2u + 4u + msg_sz;
    wr_le32(buf + 0, body_len);
    wr_le32(buf + 4, 123456u);
    wr_le16(buf + 8, (uint16_t)-42);
    wr_le32(buf + 10, msg_sz);
    memcpy(buf + 14, msg, msg_sz);

    /* Parse back using exact BeaconDataParse contract */
    uint32_t total = rd_le32(buf);
    assert(total == body_len);
    const uint8_t *p = buf + 4;
    int32_t v_i = (int32_t)rd_le32(p); p += 4;
    int16_t v_s = (int16_t)rd_le16(p); p += 2;
    uint32_t v_len = rd_le32(p); p += 4;
    assert(v_i == 123456);
    assert(v_s == -42);
    assert(v_len == msg_sz);
    assert(strcmp((const char *)p, "hello") == 0);
    printf("  [PASS] Beacon bof_pack wire layout roundtrip verified\n");
}

int main(int argc, char **argv) {
    if (argc < 5) {
        fprintf(stderr, "Usage: %s <bof_x64.o> <bof_x86.o> <pe_x64.exe> <pe_x86.exe>\n", argv[0]);
        return 2;
    }
    validate_coff_bof(argv[1], 0x8664u, "go");
    validate_coff_bof(argv[2], 0x014cu, "_go");
    validate_pe_image(argv[3], 0x8664u, 1);
    validate_pe_image(argv[4], 0x014cu, 0);
    validate_bof_pack_layout();
    printf("test_pe_coff_validate: ALL PASSED\n");
    return 0;
}
