#include "helper_common.h"

#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <fcntl.h>
#include <io.h>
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

static FARPROC find_export_by_name(uint8_t *base, DWORD size_of_image, const IMAGE_DATA_DIRECTORY *exp_dir, const char *name) {
    if (!exp_dir || exp_dir->VirtualAddress == 0 || exp_dir->Size < sizeof(IMAGE_EXPORT_DIRECTORY)) return NULL;
    if (exp_dir->VirtualAddress + sizeof(IMAGE_EXPORT_DIRECTORY) > size_of_image) return NULL;
    const IMAGE_EXPORT_DIRECTORY *exp = (const IMAGE_EXPORT_DIRECTORY *)(base + exp_dir->VirtualAddress);
    if (exp->AddressOfNames == 0 || exp->AddressOfNameOrdinals == 0 || exp->AddressOfFunctions == 0) return NULL;
    const DWORD *names = (const DWORD *)(base + exp->AddressOfNames);
    const WORD *ords = (const WORD *)(base + exp->AddressOfNameOrdinals);
    const DWORD *funcs = (const DWORD *)(base + exp->AddressOfFunctions);
    for (DWORD i = 0; i < exp->NumberOfNames; i++) {
        if (names[i] >= size_of_image) continue;
        const char *cur = (const char *)(base + names[i]);
        if (strcmp(cur, name) == 0) {
            WORD ord = ords[i];
            if (ord >= exp->NumberOfFunctions) return NULL;
            DWORD rva = funcs[ord];
            if (rva == 0 || rva >= size_of_image) return NULL;
            /* Forwarded export not supported in Phase 4b minimal loader. */
            if (rva >= exp_dir->VirtualAddress && rva < exp_dir->VirtualAddress + exp_dir->Size) return NULL;
            return (FARPROC)(base + rva);
        }
    }
    return NULL;
}

typedef long (*sc_fn_t)(void *, size_t);
typedef BOOL (WINAPI *dll_main_t)(HINSTANCE, DWORD, LPVOID);
typedef int (*exe_entry_t)(void);
typedef long (*export_fn_t)(void);

static int run_pe(uint8_t *payload, uint32_t payload_len, const char *export_name) {
    if (payload_len < sizeof(IMAGE_DOS_HEADER)) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:PE smaller than DOS header\n");
        return NNHP_EXIT_BAD_PAYLOAD;
    }
    const IMAGE_DOS_HEADER *dos = (const IMAGE_DOS_HEADER *)payload;
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:missing MZ signature\n");
        return NNHP_EXIT_BAD_PAYLOAD;
    }
    if (dos->e_lfanew <= 0 || (uint32_t)dos->e_lfanew + sizeof(IMAGE_NT_HEADERS) > payload_len) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:invalid e_lfanew offset\n");
        return NNHP_EXIT_BAD_PAYLOAD;
    }
    const IMAGE_NT_HEADERS *nt = (const IMAGE_NT_HEADERS *)(payload + dos->e_lfanew);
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

    DWORD image_size = nt->OptionalHeader.SizeOfImage;
    DWORD headers_size = nt->OptionalHeader.SizeOfHeaders;
    if (image_size == 0 || image_size > 256u * 1024u * 1024u || headers_size > payload_len || headers_size > image_size) {
        fprintf(stderr, "NNHP_ERR:invalid_payload:invalid SizeOfImage/SizeOfHeaders\n");
        return NNHP_EXIT_BAD_PAYLOAD;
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

    const IMAGE_SECTION_HEADER *sections = IMAGE_FIRST_SECTION(nt);
    for (WORD i = 0; i < nt->FileHeader.NumberOfSections; i++) {
        const IMAGE_SECTION_HEADER *sec = &sections[i];
        if (sec->SizeOfRawData == 0) continue;
        if ((uint64_t)sec->PointerToRawData + sec->SizeOfRawData > payload_len) {
            fprintf(stderr, "NNHP_ERR:invalid_payload:section %u raw data out of bounds\n", (unsigned)i);
            VirtualFree(base, 0, MEM_RELEASE);
            return NNHP_EXIT_BAD_PAYLOAD;
        }
        if ((uint64_t)sec->VirtualAddress + sec->SizeOfRawData > image_size) {
            fprintf(stderr, "NNHP_ERR:invalid_payload:section %u virtual range out of bounds\n", (unsigned)i);
            VirtualFree(base, 0, MEM_RELEASE);
            return NNHP_EXIT_BAD_PAYLOAD;
        }
        memcpy(base + sec->VirtualAddress, payload + sec->PointerToRawData, sec->SizeOfRawData);
    }

    /* Base relocations */
    uintptr_t delta = (uintptr_t)base - (uintptr_t)nt->OptionalHeader.ImageBase;
    const IMAGE_DATA_DIRECTORY *reloc_dir = &nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_BASERELOC];
    if (delta != 0 && reloc_dir->VirtualAddress != 0 && reloc_dir->Size > 0) {
        if ((uint64_t)reloc_dir->VirtualAddress + reloc_dir->Size > image_size) {
            fprintf(stderr, "NNHP_ERR:pe_reloc_failed:reloc directory out of bounds\n");
            VirtualFree(base, 0, MEM_RELEASE);
            return NNHP_EXIT_PE_IMPORT;
        }
        DWORD processed = 0;
        while (processed + sizeof(IMAGE_BASE_RELOCATION) <= reloc_dir->Size) {
            const IMAGE_BASE_RELOCATION *block = (const IMAGE_BASE_RELOCATION *)(base + reloc_dir->VirtualAddress + processed);
            if (block->SizeOfBlock < sizeof(IMAGE_BASE_RELOCATION) || processed + block->SizeOfBlock > reloc_dir->Size) break;
            DWORD count = (block->SizeOfBlock - sizeof(IMAGE_BASE_RELOCATION)) / sizeof(WORD);
            const WORD *entries = (const WORD *)((const uint8_t *)block + sizeof(IMAGE_BASE_RELOCATION));
            for (DWORD j = 0; j < count; j++) {
                WORD type = entries[j] >> 12;
                WORD offset = entries[j] & 0x0FFFu;
                DWORD rva = block->VirtualAddress + offset;
                if (type == IMAGE_REL_BASED_ABSOLUTE) continue;
                if (type == IMAGE_REL_BASED_HIGHLOW && rva + 4 <= image_size) {
                    *(uint32_t *)(base + rva) += (uint32_t)delta;
                } else if (type == IMAGE_REL_BASED_DIR64 && rva + 8 <= image_size) {
                    *(uint64_t *)(base + rva) += (uint64_t)delta;
                }
            }
            processed += block->SizeOfBlock;
        }
    }

    /* Import resolution */
    const IMAGE_DATA_DIRECTORY *imp_dir = &nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT];
    if (imp_dir->VirtualAddress != 0 && imp_dir->Size >= sizeof(IMAGE_IMPORT_DESCRIPTOR)) {
        if ((uint64_t)imp_dir->VirtualAddress + imp_dir->Size > image_size) {
            fprintf(stderr, "NNHP_ERR:pe_import_failed:import directory out of bounds\n");
            VirtualFree(base, 0, MEM_RELEASE);
            return NNHP_EXIT_PE_IMPORT;
        }
        const IMAGE_IMPORT_DESCRIPTOR *desc = (const IMAGE_IMPORT_DESCRIPTOR *)(base + imp_dir->VirtualAddress);
        while (desc->Name != 0) {
            if (desc->Name >= image_size) break;
            const char *dll_name = (const char *)(base + desc->Name);
            HMODULE mod = LoadLibraryA(dll_name);
            if (!mod) {
                fprintf(stderr, "NNHP_ERR:pe_import_failed:%s (LoadLibraryA err=%lu)\n", dll_name, GetLastError());
                VirtualFree(base, 0, MEM_RELEASE);
                return NNHP_EXIT_PE_IMPORT;
            }
            DWORD orig_rva = desc->OriginalFirstThunk ? desc->OriginalFirstThunk : desc->FirstThunk;
            IMAGE_THUNK_DATA *orig = (IMAGE_THUNK_DATA *)(base + orig_rva);
            IMAGE_THUNK_DATA *iat = (IMAGE_THUNK_DATA *)(base + desc->FirstThunk);
            while (orig->u1.AddressOfData != 0) {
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
                    const IMAGE_IMPORT_BY_NAME *ibn = (const IMAGE_IMPORT_BY_NAME *)(base + orig->u1.AddressOfData);
                    proc = GetProcAddress(mod, (const char *)ibn->Name);
                    if (!proc) {
                        fprintf(stderr, "NNHP_ERR:pe_import_failed:%s!%s\n", dll_name, (const char *)ibn->Name);
                        VirtualFree(base, 0, MEM_RELEASE);
                        return NNHP_EXIT_PE_IMPORT;
                    }
                }
                iat->u1.Function = (uintptr_t)proc;
                orig++;
                iat++;
            }
            desc++;
        }
    }

    /* Apply per-section protections */
    for (WORD i = 0; i < nt->FileHeader.NumberOfSections; i++) {
        const IMAGE_SECTION_HEADER *sec = &sections[i];
        DWORD vsize = sec->Misc.VirtualSize ? sec->Misc.VirtualSize : sec->SizeOfRawData;
        if (vsize == 0 || (uint64_t)sec->VirtualAddress + vsize > image_size) continue;
        DWORD old_prot = 0;
        VirtualProtect(base + sec->VirtualAddress, vsize, section_protect(sec->Characteristics), &old_prot);
    }
    FlushInstructionCache(GetCurrentProcess(), base, image_size);

    /* TLS callbacks */
    const IMAGE_DATA_DIRECTORY *tls_dir = &nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_TLS];
    if (tls_dir->VirtualAddress != 0 && tls_dir->Size >= sizeof(IMAGE_TLS_DIRECTORY)) {
        const IMAGE_TLS_DIRECTORY *tls = (const IMAGE_TLS_DIRECTORY *)(base + tls_dir->VirtualAddress);
        if (tls->AddressOfCallBacks != 0) {
            PIMAGE_TLS_CALLBACK *cb = (PIMAGE_TLS_CALLBACK *)(uintptr_t)tls->AddressOfCallBacks;
            while (*cb) {
                (*cb)((PVOID)base, DLL_PROCESS_ATTACH, NULL);
                cb++;
            }
        }
    }

    int is_dll = (nt->FileHeader.Characteristics & IMAGE_FILE_DLL) != 0;
    DWORD ep_rva = nt->OptionalHeader.AddressOfEntryPoint;
    int rc = 0;
    fflush(stdout);
    fflush(stderr);

    if (is_dll) {
        if (ep_rva != 0 && ep_rva < image_size) {
            dll_main_t dll_main = (dll_main_t)(base + ep_rva);
            if (!dll_main((HINSTANCE)base, DLL_PROCESS_ATTACH, NULL)) {
                fprintf(stderr, "NNHP_ERR:pe_entry_failed:DllMain returned FALSE\n");
                return NNHP_EXIT_PE_IMPORT;
            }
        }
        if (export_name && export_name[0] != '\0') {
            const IMAGE_DATA_DIRECTORY *exp_dir = &nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_EXPORT];
            FARPROC fn = find_export_by_name(base, image_size, exp_dir, export_name);
            if (!fn) {
                fprintf(stderr, "NNHP_ERR:pe_export_not_found:%s\n", export_name);
                return NNHP_EXIT_PE_IMPORT;
            }
            export_fn_t exp_fn = (export_fn_t)(uintptr_t)fn;
            rc = (int)(exp_fn() & 0xffL);
        }
    } else {
        if (ep_rva == 0 || ep_rva >= image_size) {
            fprintf(stderr, "NNHP_ERR:invalid_payload:EXE missing entry point\n");
            return NNHP_EXIT_BAD_PAYLOAD;
        }
        exe_entry_t entry = (exe_entry_t)(base + ep_rva);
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
