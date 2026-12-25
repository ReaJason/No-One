#include "helper_common.h"

#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <fcntl.h>
#include <io.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#if defined(_WIN64)
#define EXPECTED_MACHINE IMAGE_FILE_MACHINE_AMD64
#define EXPECTED_OPT_MAGIC IMAGE_NT_OPTIONAL_HDR64_MAGIC
#define PLATFORM_STR "windows-x86_64-64"
#else
#define EXPECTED_MACHINE IMAGE_FILE_MACHINE_I386
#define EXPECTED_OPT_MAGIC IMAGE_NT_OPTIONAL_HDR32_MAGIC
#define PLATFORM_STR "windows-x86-32"
#endif

static inline int range_ok(uint64_t off, uint64_t len, uint64_t total) {
    return off <= total && len <= total - off;
}

static int cstr_rva_ok(const uint8_t *base, uint32_t image_size, uint32_t rva, const char **out_str) {
    if (rva == 0 || rva >= image_size) {
        return 0;
    }
    const uint8_t *p = base + rva;
    uint32_t max_len = image_size - rva;
    const void *nul = memchr(p, '\0', (size_t)max_len);
    if (!nul) {
        return 0;
    }
    if (out_str) {
        *out_str = (const char *)p;
    }
    return 1;
}

static const IMAGE_DATA_DIRECTORY *get_data_dir(const IMAGE_NT_HEADERS *nt, DWORD idx) {
    if (idx >= IMAGE_NUMBEROF_DIRECTORY_ENTRIES) {
        return NULL;
    }
    if (nt->OptionalHeader.NumberOfRvaAndSizes <= idx) {
        return NULL;
    }
    uint64_t min_opt = (uint64_t)offsetof(IMAGE_OPTIONAL_HEADER, DataDirectory) +
                       ((uint64_t)idx + 1u) * (uint64_t)sizeof(IMAGE_DATA_DIRECTORY);
    if ((uint64_t)nt->FileHeader.SizeOfOptionalHeader < min_opt) {
        return NULL;
    }
    return &nt->OptionalHeader.DataDirectory[idx];
}

static int read_exact(uint8_t *dst, size_t len) {
    size_t done = 0;
    while (done < len) {
        size_t chunk = len - done;
        if (chunk > 0x100000u) chunk = 0x100000u;
        int n = _read(_fileno(stdin), dst + done, (unsigned int)chunk);
        if (n <= 0) return -1;
        done += (size_t)n;
    }
    return 0;
}

static DWORD section_protect(DWORD ch) {
    int r = (ch & IMAGE_SCN_MEM_READ) != 0;
    int w = (ch & IMAGE_SCN_MEM_WRITE) != 0;
    int x = (ch & IMAGE_SCN_MEM_EXECUTE) != 0;
    if (x) {
        if (w) return PAGE_EXECUTE_READWRITE;
        if (r) return PAGE_EXECUTE_READ;
        return PAGE_EXECUTE;
    }
    if (w) return PAGE_READWRITE;
    if (r) return PAGE_READONLY;
    return PAGE_NOACCESS;
}

static int resolve_export_by_name(
    uint8_t *base,
    DWORD size_of_image,
    const IMAGE_DATA_DIRECTORY *exp_dir,
    const char *name,
    FARPROC *out_fn,
    const char **out_err_code,
    const char **out_err_msg) {
    *out_fn = NULL;
    if (!exp_dir || exp_dir->VirtualAddress == 0 || exp_dir->Size < sizeof(IMAGE_EXPORT_DIRECTORY)) {
        *out_err_code = "pe_export_not_found";
        *out_err_msg = name;
        return -1;
    }
    if (!range_ok((uint64_t)exp_dir->VirtualAddress, (uint64_t)exp_dir->Size, (uint64_t)size_of_image)) {
        *out_err_code = "invalid_payload";
        *out_err_msg = "export directory out of bounds";
        return -2;
    }
    const IMAGE_EXPORT_DIRECTORY *exp = (const IMAGE_EXPORT_DIRECTORY *)(base + exp_dir->VirtualAddress);
    if (exp->NumberOfNames == 0 || exp->NumberOfFunctions == 0 ||
        exp->AddressOfNames == 0 || exp->AddressOfNameOrdinals == 0 || exp->AddressOfFunctions == 0) {
        *out_err_code = "pe_export_not_found";
        *out_err_msg = name;
        return -1;
    }
    uint64_t names_bytes = (uint64_t)exp->NumberOfNames * (uint64_t)sizeof(DWORD);
    uint64_t ords_bytes = (uint64_t)exp->NumberOfNames * (uint64_t)sizeof(WORD);
    uint64_t funcs_bytes = (uint64_t)exp->NumberOfFunctions * (uint64_t)sizeof(DWORD);
    if (!range_ok((uint64_t)exp->AddressOfNames, names_bytes, (uint64_t)size_of_image) ||
        !range_ok((uint64_t)exp->AddressOfNameOrdinals, ords_bytes, (uint64_t)size_of_image) ||
        !range_ok((uint64_t)exp->AddressOfFunctions, funcs_bytes, (uint64_t)size_of_image)) {
        *out_err_code = "invalid_payload";
        *out_err_msg = "export directory table arrays out of bounds";
        return -2;
    }
    const DWORD *names = (const DWORD *)(base + exp->AddressOfNames);
    const WORD *ords = (const WORD *)(base + exp->AddressOfNameOrdinals);
    const DWORD *funcs = (const DWORD *)(base + exp->AddressOfFunctions);
    uint64_t exp_start = (uint64_t)exp_dir->VirtualAddress;
    uint64_t exp_end = exp_start + (uint64_t)exp_dir->Size;
    for (DWORD i = 0; i < exp->NumberOfNames; i++) {
        const char *cur = NULL;
        if (!cstr_rva_ok(base, size_of_image, names[i], &cur)) {
            *out_err_code = "invalid_payload";
            *out_err_msg = "export symbol name out of bounds";
            return -2;
        }
        if (strcmp(cur, name) == 0) {
            WORD ord = ords[i];
            if ((DWORD)ord >= exp->NumberOfFunctions) {
                *out_err_code = "invalid_payload";
                *out_err_msg = "export ordinal out of bounds";
                return -2;
            }
            DWORD rva = funcs[ord];
            if (rva == 0 || rva >= size_of_image) {
                *out_err_code = "invalid_payload";
                *out_err_msg = "export function RVA out of bounds";
                return -2;
            }
            if ((uint64_t)rva >= exp_start && (uint64_t)rva < exp_end) {
                *out_err_code = "pe_forwarded_export_unsupported";
                *out_err_msg = name;
                return -3;
            }
            *out_fn = (FARPROC)(uintptr_t)(base + rva);
            return 0;
        }
    }
    *out_err_code = "pe_export_not_found";
    *out_err_msg = name;
    return -1;
}

typedef long (*sc_fn_t)(void *, size_t);
typedef BOOL (WINAPI *dll_main_t)(HINSTANCE, DWORD, LPVOID);
typedef int (*exe_entry_t)(void);
typedef long (*export_fn_t)(void);

static int run_pe(uint8_t *payload, uint32_t payload_len, const char *export_name) {
    if (!range_ok(0, sizeof(IMAGE_DOS_HEADER), payload_len)) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:PE smaller than DOS header\n");
        return NNHP_EXIT_BAD_PAYLOAD;
    }
    const IMAGE_DOS_HEADER *dos = (const IMAGE_DOS_HEADER *)payload;
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:missing MZ signature\n");
        return NNHP_EXIT_BAD_PAYLOAD;
    }
    if (dos->e_lfanew <= 0) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:invalid e_lfanew offset\n");
        return NNHP_EXIT_BAD_PAYLOAD;
    }
    uint64_t nt_off = (uint64_t)(uint32_t)dos->e_lfanew;
    if (!range_ok(nt_off, sizeof(IMAGE_NT_HEADERS), payload_len)) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:invalid e_lfanew offset\n");
        return NNHP_EXIT_BAD_PAYLOAD;
    }
    const IMAGE_NT_HEADERS *nt = (const IMAGE_NT_HEADERS *)(payload + (size_t)nt_off);
    if (nt->Signature != IMAGE_NT_SIGNATURE) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:missing PE signature\n");
        return NNHP_EXIT_BAD_PAYLOAD;
    }
    if (nt->FileHeader.Machine != EXPECTED_MACHINE) {
        fprintf(stderr, "NNHP_ERR:pe_arch_mismatch:machine=0x%04x expected=0x%04x\n",
                (unsigned)nt->FileHeader.Machine, (unsigned)EXPECTED_MACHINE);
        return NNHP_EXIT_BAD_PAYLOAD;
    }
    if (nt->OptionalHeader.Magic != EXPECTED_OPT_MAGIC) {
        fprintf(stderr, "NNHP_ERR:pe_arch_mismatch:optional header magic=0x%04x\n",
                (unsigned)nt->OptionalHeader.Magic);
        return NNHP_EXIT_BAD_PAYLOAD;
    }

    WORD opt_size = nt->FileHeader.SizeOfOptionalHeader;
    if (opt_size < offsetof(IMAGE_OPTIONAL_HEADER, DataDirectory)) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:SizeOfOptionalHeader too small\n");
        return NNHP_EXIT_BAD_PAYLOAD;
    }
    uint64_t sec_table_off = nt_off + (uint64_t)offsetof(IMAGE_NT_HEADERS, OptionalHeader) + (uint64_t)opt_size;
    uint64_t sec_table_bytes = (uint64_t)nt->FileHeader.NumberOfSections * (uint64_t)sizeof(IMAGE_SECTION_HEADER);
    if (!range_ok(sec_table_off, sec_table_bytes, payload_len)) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:section table out of bounds\n");
        return NNHP_EXIT_BAD_PAYLOAD;
    }

    DWORD image_size = nt->OptionalHeader.SizeOfImage;
    DWORD headers_size = nt->OptionalHeader.SizeOfHeaders;
    if (image_size == 0 || image_size > 256u * 1024u * 1024u ||
        headers_size == 0 || headers_size > payload_len || headers_size > image_size) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:invalid SizeOfImage/SizeOfHeaders\n");
        return NNHP_EXIT_BAD_PAYLOAD;
    }

    const IMAGE_SECTION_HEADER *sections = (const IMAGE_SECTION_HEADER *)(payload + (size_t)sec_table_off);
    for (WORD i = 0; i < nt->FileHeader.NumberOfSections; i++) {
        const IMAGE_SECTION_HEADER *sec = &sections[i];
        DWORD vaddr = sec->VirtualAddress;
        DWORD vsize = sec->Misc.VirtualSize;
        DWORD raw_size = sec->SizeOfRawData;
        DWORD raw_ptr = sec->PointerToRawData;
        if (vsize > 0 && !range_ok((uint64_t)vaddr, (uint64_t)vsize, (uint64_t)image_size)) {
            fprintf(stderr, "NNHP_ERR:invalid_payload:section %u VirtualSize out of bounds\n", (unsigned)i);
            return NNHP_EXIT_BAD_PAYLOAD;
        }
        if (raw_size > 0) {
            if (!range_ok((uint64_t)raw_ptr, (uint64_t)raw_size, (uint64_t)payload_len)) {
                fprintf(stderr, "NNHP_ERR:invalid_payload:section %u raw data out of bounds\n", (unsigned)i);
                return NNHP_EXIT_BAD_PAYLOAD;
            }
            if (!range_ok((uint64_t)vaddr, (uint64_t)raw_size, (uint64_t)image_size)) {
                fprintf(stderr, "NNHP_ERR:invalid_payload:section %u virtual range out of bounds\n", (unsigned)i);
                return NNHP_EXIT_BAD_PAYLOAD;
            }
        }
    }

    int is_dll = (nt->FileHeader.Characteristics & IMAGE_FILE_DLL) != 0;
    DWORD ep_rva = nt->OptionalHeader.AddressOfEntryPoint;
    if (is_dll) {
        if (ep_rva >= image_size) {
            fprintf(stderr, "NNHP_ERR:pe_bad_entrypoint:DLL AddressOfEntryPoint out of bounds\n");
            return NNHP_EXIT_BAD_PAYLOAD;
        }
    } else {
        if (ep_rva == 0 || ep_rva >= image_size) {
            fprintf(stderr, "NNHP_ERR:pe_bad_entrypoint:EXE entry point missing or out of bounds\n");
            return NNHP_EXIT_BAD_PAYLOAD;
        }
    }

    uint8_t *base = (uint8_t *)VirtualAlloc(
        (LPVOID)(uintptr_t)nt->OptionalHeader.ImageBase,
        image_size,
        MEM_RESERVE | MEM_COMMIT,
        PAGE_READWRITE);
    if (!base) {
        base = (uint8_t *)VirtualAlloc(NULL, image_size, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    }
    if (!base) {
        fprintf(stderr, "NNHP_ERR:mem_protect:VirtualAlloc failed err=%lu\n", GetLastError());
        return NNHP_EXIT_MEM_PROT;
    }

    memcpy(base, payload, headers_size);

    for (WORD i = 0; i < nt->FileHeader.NumberOfSections; i++) {
        const IMAGE_SECTION_HEADER *sec = &sections[i];
        if (sec->SizeOfRawData == 0) continue;
        memcpy(base + sec->VirtualAddress, payload + sec->PointerToRawData, sec->SizeOfRawData);
    }

    uintptr_t delta = (uintptr_t)base - (uintptr_t)nt->OptionalHeader.ImageBase;
    const IMAGE_DATA_DIRECTORY *reloc_dir = get_data_dir(nt, IMAGE_DIRECTORY_ENTRY_BASERELOC);
    if (delta != 0) {
        if ((nt->FileHeader.Characteristics & IMAGE_FILE_RELOCS_STRIPPED) != 0) {
            fprintf(stderr, "NNHP_ERR:pe_reloc_missing:image rebased but base relocations missing or stripped\n");
            VirtualFree(base, 0, MEM_RELEASE);
            return NNHP_EXIT_PE_IMPORT;
        }
        if (reloc_dir && (reloc_dir->VirtualAddress != 0 || reloc_dir->Size != 0)) {
            if (reloc_dir->VirtualAddress == 0 || reloc_dir->Size == 0 ||
                !range_ok((uint64_t)reloc_dir->VirtualAddress, (uint64_t)reloc_dir->Size, (uint64_t)image_size)) {
                fprintf(stderr, "NNHP_ERR:pe_reloc_oob:relocation directory out of bounds\n");
                VirtualFree(base, 0, MEM_RELEASE);
                return NNHP_EXIT_PE_IMPORT;
            }
            uint64_t processed = 0;
            while (processed < (uint64_t)reloc_dir->Size) {
                if (!range_ok(processed, sizeof(IMAGE_BASE_RELOCATION), (uint64_t)reloc_dir->Size)) {
                    fprintf(stderr, "NNHP_ERR:pe_reloc_oob:truncated relocation block header\n");
                    VirtualFree(base, 0, MEM_RELEASE);
                    return NNHP_EXIT_PE_IMPORT;
                }
                const IMAGE_BASE_RELOCATION *block =
                    (const IMAGE_BASE_RELOCATION *)(base + reloc_dir->VirtualAddress + (size_t)processed);
                if (block->SizeOfBlock < sizeof(IMAGE_BASE_RELOCATION) ||
                    ((block->SizeOfBlock - sizeof(IMAGE_BASE_RELOCATION)) % sizeof(WORD)) != 0 ||
                    !range_ok(processed, (uint64_t)block->SizeOfBlock, (uint64_t)reloc_dir->Size)) {
                    fprintf(stderr, "NNHP_ERR:pe_reloc_oob:invalid relocation block size\n");
                    VirtualFree(base, 0, MEM_RELEASE);
                    return NNHP_EXIT_PE_IMPORT;
                }
                DWORD count = (block->SizeOfBlock - (DWORD)sizeof(IMAGE_BASE_RELOCATION)) / (DWORD)sizeof(WORD);
                const WORD *entries = (const WORD *)((const uint8_t *)block + sizeof(IMAGE_BASE_RELOCATION));
                for (DWORD j = 0; j < count; j++) {
                    WORD type = entries[j] >> 12;
                    WORD offset = entries[j] & 0x0FFFu;
                    if (type == IMAGE_REL_BASED_ABSOLUTE) continue;
                    uint64_t rva64 = (uint64_t)block->VirtualAddress + (uint64_t)offset;
                    if (type == IMAGE_REL_BASED_HIGHLOW) {
                        if (!range_ok(rva64, sizeof(uint32_t), (uint64_t)image_size)) {
                            fprintf(stderr, "NNHP_ERR:pe_reloc_oob:HIGHLOW relocation RVA out of bounds\n");
                            VirtualFree(base, 0, MEM_RELEASE);
                            return NNHP_EXIT_PE_IMPORT;
                        }
                        uint32_t v = 0;
                        memcpy(&v, base + (size_t)rva64, sizeof(v));
                        v += (uint32_t)delta;
                        memcpy(base + (size_t)rva64, &v, sizeof(v));
                    } else if (type == IMAGE_REL_BASED_DIR64) {
                        if (!range_ok(rva64, sizeof(uint64_t), (uint64_t)image_size)) {
                            fprintf(stderr, "NNHP_ERR:pe_reloc_oob:DIR64 relocation RVA out of bounds\n");
                            VirtualFree(base, 0, MEM_RELEASE);
                            return NNHP_EXIT_PE_IMPORT;
                        }
                        uint64_t v = 0;
                        memcpy(&v, base + (size_t)rva64, sizeof(v));
                        v += (uint64_t)delta;
                        memcpy(base + (size_t)rva64, &v, sizeof(v));
                    } else {
                        fprintf(stderr, "NNHP_ERR:pe_reloc_oob:unsupported relocation type %u\n", (unsigned)type);
                        VirtualFree(base, 0, MEM_RELEASE);
                        return NNHP_EXIT_PE_IMPORT;
                    }
                }
                processed += (uint64_t)block->SizeOfBlock;
            }
        }
    }

    const IMAGE_DATA_DIRECTORY *imp_dir = get_data_dir(nt, IMAGE_DIRECTORY_ENTRY_IMPORT);
    if (imp_dir && (imp_dir->VirtualAddress != 0 || imp_dir->Size != 0)) {
        if (imp_dir->VirtualAddress == 0 || imp_dir->Size < sizeof(IMAGE_IMPORT_DESCRIPTOR) ||
            !range_ok((uint64_t)imp_dir->VirtualAddress, (uint64_t)imp_dir->Size, (uint64_t)image_size)) {
            fprintf(stderr, "NNHP_ERR:pe_import_failed:import directory out of bounds\n");
            VirtualFree(base, 0, MEM_RELEASE);
            return NNHP_EXIT_PE_IMPORT;
        }
        uint64_t desc_off = 0;
        while (desc_off + sizeof(IMAGE_IMPORT_DESCRIPTOR) <= (uint64_t)imp_dir->Size) {
            uint64_t desc_rva = (uint64_t)imp_dir->VirtualAddress + desc_off;
            if (!range_ok(desc_rva, sizeof(IMAGE_IMPORT_DESCRIPTOR), (uint64_t)image_size)) {
                fprintf(stderr, "NNHP_ERR:pe_import_failed:import descriptor out of bounds\n");
                VirtualFree(base, 0, MEM_RELEASE);
                return NNHP_EXIT_PE_IMPORT;
            }
            const IMAGE_IMPORT_DESCRIPTOR *desc = (const IMAGE_IMPORT_DESCRIPTOR *)(base + (size_t)desc_rva);
            if (desc->Name == 0 && desc->FirstThunk == 0 && desc->OriginalFirstThunk == 0) {
                break;
            }
            if (desc->Name == 0 || desc->FirstThunk == 0) {
                fprintf(stderr, "NNHP_ERR:pe_import_failed:malformed import descriptor\n");
                VirtualFree(base, 0, MEM_RELEASE);
                return NNHP_EXIT_PE_IMPORT;
            }
            const char *dll_name = NULL;
            if (!cstr_rva_ok(base, image_size, desc->Name, &dll_name)) {
                fprintf(stderr, "NNHP_ERR:pe_import_failed:import DLL name out of bounds\n");
                VirtualFree(base, 0, MEM_RELEASE);
                return NNHP_EXIT_PE_IMPORT;
            }
            HMODULE mod = LoadLibraryA(dll_name);
            if (!mod) {
                fprintf(stderr, "NNHP_ERR:pe_import_failed:%s (LoadLibraryA err=%lu)\n", dll_name, GetLastError());
                VirtualFree(base, 0, MEM_RELEASE);
                return NNHP_EXIT_PE_IMPORT;
            }
            uint64_t orig_rva = (uint64_t)(desc->OriginalFirstThunk != 0 ? desc->OriginalFirstThunk : desc->FirstThunk);
            uint64_t iat_rva = (uint64_t)desc->FirstThunk;
            while (1) {
                if (!range_ok(orig_rva, sizeof(IMAGE_THUNK_DATA), (uint64_t)image_size) ||
                    !range_ok(iat_rva, sizeof(IMAGE_THUNK_DATA), (uint64_t)image_size)) {
                    fprintf(stderr, "NNHP_ERR:pe_import_failed:import thunk out of bounds in %s\n", dll_name);
                    VirtualFree(base, 0, MEM_RELEASE);
                    return NNHP_EXIT_PE_IMPORT;
                }
                const IMAGE_THUNK_DATA *orig = (const IMAGE_THUNK_DATA *)(base + (size_t)orig_rva);
                IMAGE_THUNK_DATA *iat = (IMAGE_THUNK_DATA *)(base + (size_t)iat_rva);
                if (orig->u1.AddressOfData == 0) {
                    break;
                }
                FARPROC proc = NULL;
                if (IMAGE_SNAP_BY_ORDINAL(orig->u1.Ordinal)) {
                    LPCSTR ord = (LPCSTR)(uintptr_t)IMAGE_ORDINAL(orig->u1.Ordinal);
                    proc = GetProcAddress(mod, ord);
                    if (!proc) {
                        fprintf(stderr, "NNHP_ERR:pe_import_failed:%s!#%lu\n", dll_name, (unsigned long)IMAGE_ORDINAL(orig->u1.Ordinal));
                        VirtualFree(base, 0, MEM_RELEASE);
                        return NNHP_EXIT_PE_IMPORT;
                    }
                } else {
                    uint64_t ibn_rva = (uint64_t)orig->u1.AddressOfData;
                    const char *sym_name = NULL;
                    uint64_t name_off = ibn_rva + (uint64_t)offsetof(IMAGE_IMPORT_BY_NAME, Name);
                    if (!range_ok(ibn_rva, (uint64_t)offsetof(IMAGE_IMPORT_BY_NAME, Name) + 1u, (uint64_t)image_size) ||
                        name_off >= (uint64_t)image_size ||
                        !cstr_rva_ok(base, image_size, (uint32_t)name_off, &sym_name)) {
                        fprintf(stderr, "NNHP_ERR:pe_import_failed:import symbol name out of bounds in %s\n", dll_name);
                        VirtualFree(base, 0, MEM_RELEASE);
                        return NNHP_EXIT_PE_IMPORT;
                    }
                    proc = GetProcAddress(mod, sym_name);
                    if (!proc) {
                        fprintf(stderr, "NNHP_ERR:pe_import_failed:%s!%s\n", dll_name, sym_name);
                        VirtualFree(base, 0, MEM_RELEASE);
                        return NNHP_EXIT_PE_IMPORT;
                    }
                }
                iat->u1.Function = (uintptr_t)proc;
                orig_rva += sizeof(IMAGE_THUNK_DATA);
                iat_rva += sizeof(IMAGE_THUNK_DATA);
            }
            desc_off += sizeof(IMAGE_IMPORT_DESCRIPTOR);
        }
    }

    for (WORD i = 0; i < nt->FileHeader.NumberOfSections; i++) {
        const IMAGE_SECTION_HEADER *sec = &sections[i];
        DWORD vsize = sec->Misc.VirtualSize ? sec->Misc.VirtualSize : sec->SizeOfRawData;
        if (vsize == 0 || !range_ok((uint64_t)sec->VirtualAddress, (uint64_t)vsize, (uint64_t)image_size)) continue;
        DWORD old_prot = 0;
        if (!VirtualProtect(base + sec->VirtualAddress, vsize, section_protect(sec->Characteristics), &old_prot)) {
            fprintf(stderr, "NNHP_ERR:mem_protect:section %u VirtualProtect failed err=%lu\n", (unsigned)i, GetLastError());
            VirtualFree(base, 0, MEM_RELEASE);
            return NNHP_EXIT_MEM_PROT;
        }
    }
    FlushInstructionCache(GetCurrentProcess(), base, image_size);

    uint64_t base_va = (uint64_t)(uintptr_t)base;
    uint64_t end_va = base_va + (uint64_t)image_size;

    const IMAGE_DATA_DIRECTORY *tls_dir = get_data_dir(nt, IMAGE_DIRECTORY_ENTRY_TLS);
    if (tls_dir && (tls_dir->VirtualAddress != 0 || tls_dir->Size != 0)) {
        if (tls_dir->VirtualAddress == 0 || tls_dir->Size < sizeof(IMAGE_TLS_DIRECTORY) ||
            !range_ok((uint64_t)tls_dir->VirtualAddress, sizeof(IMAGE_TLS_DIRECTORY), (uint64_t)image_size)) {
            fprintf(stderr, "NNHP_ERR:invalid_payload:TLS directory out of bounds\n");
            VirtualFree(base, 0, MEM_RELEASE);
            return NNHP_EXIT_BAD_PAYLOAD;
        }
        const IMAGE_TLS_DIRECTORY *tls = (const IMAGE_TLS_DIRECTORY *)(base + tls_dir->VirtualAddress);
        if (tls->AddressOfCallBacks != 0) {
            uint64_t cb_arr_va = (uint64_t)tls->AddressOfCallBacks;
            if (cb_arr_va < base_va || cb_arr_va >= end_va) {
                fprintf(stderr, "NNHP_ERR:invalid_payload:TLS AddressOfCallBacks outside image\n");
                VirtualFree(base, 0, MEM_RELEASE);
                return NNHP_EXIT_BAD_PAYLOAD;
            }
            uint64_t cb_off = cb_arr_va - base_va;
            while (1) {
                if (!range_ok(cb_off, sizeof(PIMAGE_TLS_CALLBACK), (uint64_t)image_size)) {
                    fprintf(stderr, "NNHP_ERR:invalid_payload:TLS callback array out of bounds\n");
                    VirtualFree(base, 0, MEM_RELEASE);
                    return NNHP_EXIT_BAD_PAYLOAD;
                }
                PIMAGE_TLS_CALLBACK fn = NULL;
                memcpy(&fn, base + (size_t)cb_off, sizeof(fn));
                if (!fn) {
                    break;
                }
                uint64_t fn_va = (uint64_t)(uintptr_t)fn;
                if (fn_va < base_va || fn_va >= end_va) {
                    fprintf(stderr, "NNHP_ERR:invalid_payload:TLS callback target outside image\n");
                    VirtualFree(base, 0, MEM_RELEASE);
                    return NNHP_EXIT_BAD_PAYLOAD;
                }
                fn((PVOID)base, DLL_PROCESS_ATTACH, NULL);
                cb_off += sizeof(PIMAGE_TLS_CALLBACK);
            }
        }
    }

    int rc = 0;
    fflush(stdout);
    fflush(stderr);

    if (is_dll) {
        if (ep_rva != 0) {
            dll_main_t dll_main = (dll_main_t)(uintptr_t)(base + ep_rva);
            if (!dll_main((HINSTANCE)base, DLL_PROCESS_ATTACH, NULL)) {
                fprintf(stderr, "NNHP_ERR:pe_entry_failed:DllMain returned FALSE\n");
                return NNHP_EXIT_PE_IMPORT;
            }
        }
        if (export_name && export_name[0] != '\0') {
            const IMAGE_DATA_DIRECTORY *exp_dir = get_data_dir(nt, IMAGE_DIRECTORY_ENTRY_EXPORT);
            FARPROC fn = NULL;
            const char *err_code = NULL;
            const char *err_msg = NULL;
            int erc = resolve_export_by_name(base, image_size, exp_dir, export_name, &fn, &err_code, &err_msg);
            if (erc != 0 || !fn) {
                fprintf(stderr, "NNHP_ERR:%s:%s\n",
                        err_code ? err_code : "pe_export_not_found",
                        err_msg ? err_msg : export_name);
                return (erc == -2) ? NNHP_EXIT_BAD_PAYLOAD : NNHP_EXIT_PE_IMPORT;
            }
            export_fn_t exp_fn = (export_fn_t)(uintptr_t)fn;
            rc = (int)(exp_fn() & 0xffL);
        }
    } else {
        exe_entry_t entry = (exe_entry_t)(uintptr_t)(base + ep_rva);
        rc = entry();
    }

    fflush(stdout);
    fflush(stderr);
    return rc;
}

int main(void) {
    _setmode(_fileno(stdin), _O_BINARY);
    _setmode(_fileno(stdout), _O_BINARY);
    _setmode(_fileno(stderr), _O_BINARY);

    HANDLE job = CreateJobObjectA(NULL, NULL);
    if (job) {
        JOBOBJECT_EXTENDED_LIMIT_INFORMATION jeli;
        ZeroMemory(&jeli, sizeof(jeli));
        jeli.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
        if (SetInformationJobObject(job, JobObjectExtendedLimitInformation, &jeli, sizeof(jeli))) {
            (void)AssignProcessToJobObject(job, GetCurrentProcess());
        }
    }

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
        fprintf(stdout, "NNHP_OK platform=%s pid=%lu\n", PLATFORM_STR, GetCurrentProcessId());
        fflush(stdout);
        return 0;
    }

    if (hdr.payload_len == 0) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:empty payload\n");
        return NNHP_EXIT_BAD_PAYLOAD;
    }
    uint8_t *payload = (uint8_t *)malloc(hdr.payload_len);
    if (!payload || read_exact(payload, hdr.payload_len) != 0) {
        free(payload);
        fprintf(stderr, "NNHP_ERR:bad_frame:truncated payload\n");
        return NNHP_EXIT_BAD_FRAME;
    }
    uint8_t *arg_buf = (uint8_t *)calloc(1, hdr.arg_len + 1);
    if (!arg_buf || (hdr.arg_len > 0 && read_exact(arg_buf, hdr.arg_len) != 0)) {
        free(arg_buf);
        free(payload);
        fprintf(stderr, "NNHP_ERR:bad_frame:truncated arg buffer\n");
        return NNHP_EXIT_BAD_FRAME;
    }

    int rc = 0;
    if (hdr.mode == NNHP_MODE_SHELLCODE) {
        if (hdr.entry_offset >= hdr.payload_len) {
            fprintf(stderr, "NNHP_ERR:invalid_payload:entry_offset out of bounds\n");
            rc = NNHP_EXIT_BAD_PAYLOAD;
        } else {
            void *mem = VirtualAlloc(NULL, hdr.payload_len, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
            if (!mem) {
                fprintf(stderr, "NNHP_ERR:mem_protect:VirtualAlloc failed err=%lu\n", GetLastError());
                rc = NNHP_EXIT_MEM_PROT;
            } else {
                memcpy(mem, payload, hdr.payload_len);
                FlushInstructionCache(GetCurrentProcess(), mem, hdr.payload_len);
                DWORD old_prot = 0;
                if (!VirtualProtect(mem, hdr.payload_len, PAGE_EXECUTE_READ, &old_prot)) {
                    fprintf(stderr, "NNHP_ERR:mem_protect:VirtualProtect RX failed err=%lu\n", GetLastError());
                    VirtualFree(mem, 0, MEM_RELEASE);
                    rc = NNHP_EXIT_MEM_PROT;
                } else {
                    free(payload);
                    payload = NULL;
                    fflush(stdout);
                    fflush(stderr);
                    sc_fn_t entry = (sc_fn_t)((uintptr_t)((uint8_t *)mem + hdr.entry_offset));
                    long sc_rc = entry((void *)arg_buf, (size_t)hdr.arg_len);
                    fflush(stdout);
                    fflush(stderr);
                    VirtualFree(mem, 0, MEM_RELEASE);
                    rc = (int)(sc_rc & 0xffL);
                }
            }
        }
    } else if (hdr.mode == NNHP_MODE_PE) {
        rc = run_pe(payload, hdr.payload_len, (const char *)arg_buf);
    } else {
        fprintf(stderr, "NNHP_ERR:bad_frame:unsupported mode %u\n", (unsigned)hdr.mode);
        rc = NNHP_EXIT_BAD_FRAME;
    }

    free(arg_buf);
    free(payload);
    return rc;
}
