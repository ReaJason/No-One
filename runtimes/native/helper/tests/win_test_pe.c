#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

/* Exercises static TLS (.tls init data + zero-fill + callback) and PEB/IAT GetCommandLine */
static __thread int g_tls_magic = 0x12345678;
static __thread unsigned char g_tls_zero[64];

static volatile int g_tls_cb_called = 0;

static void NTAPI test_tls_callback(PVOID dll, DWORD reason, PVOID reserved) {
    (void)dll;
    (void)reserved;
    if (reason == DLL_PROCESS_ATTACH) {
        g_tls_cb_called = 1;
    }
}

#if defined(_WIN64)
__attribute__((section(".CRT$XLB"), used))
PIMAGE_TLS_CALLBACK p_test_tls_callback = test_tls_callback;
#else
__attribute__((section(".CRT$XLB"), used))
PIMAGE_TLS_CALLBACK p_test_tls_callback = test_tls_callback;
#endif

static LONG CALLBACK veh_handler(PEXCEPTION_POINTERS ep) {
    if (ep && ep->ExceptionRecord && ep->ExceptionRecord->ExceptionCode == 0xE0000001u) {
        return EXCEPTION_CONTINUE_EXECUTION;
    }
    return EXCEPTION_CONTINUE_SEARCH;
}

int main(int argc, char **argv) {
    const char *cmda = GetCommandLineA();
    const wchar_t *cmdw = GetCommandLineW();

    printf("tls_magic=0x%x tls_zero0=%u tls_cb=%d argc=%d arg1=%s cmda=%s cmdw_len=%u\n",
           g_tls_magic,
           (unsigned)g_tls_zero[0],
           g_tls_cb_called,
           argc,
           argc > 1 ? argv[1] : "",
           cmda ? cmda : "",
           cmdw ? (unsigned)wcslen(cmdw) : 0u);

    PVOID h = AddVectoredExceptionHandler(1, veh_handler);
    if (h) {
        RaiseException(0xE0000001u, 0, 0, NULL);
        RemoveVectoredExceptionHandler(h);
    }
    return (g_tls_magic == 0x12345678 && g_tls_zero[0] == 0) ? 0 : 1;
}
