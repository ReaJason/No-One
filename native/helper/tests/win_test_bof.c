#define WIN32_LEAN_AND_MEAN
#include <windows.h>

typedef struct {
    char *original;
    char *buffer;
    int length;
    int size;
} datap;

typedef struct {
    char *original;
    char *buffer;
    int length;
    int size;
} formatp;

#define CALLBACK_OUTPUT      0x0
#define CALLBACK_OUTPUT_OEM  0x1e
#define CALLBACK_ERROR       0x0d
#define CALLBACK_OUTPUT_UTF8 0x20

DECLSPEC_IMPORT void BeaconDataParse(datap *parser, char *buffer, int size);
DECLSPEC_IMPORT int BeaconDataInt(datap *parser);
DECLSPEC_IMPORT short BeaconDataShort(datap *parser);
DECLSPEC_IMPORT int BeaconDataLength(datap *parser);
DECLSPEC_IMPORT char *BeaconDataExtract(datap *parser, int *size);

DECLSPEC_IMPORT void BeaconPrintf(int type, char *fmt, ...);
DECLSPEC_IMPORT void BeaconOutput(int type, char *data, int len);

DECLSPEC_IMPORT void BeaconFormatAlloc(formatp *format, int maxsz);
DECLSPEC_IMPORT void BeaconFormatReset(formatp *format);
DECLSPEC_IMPORT void BeaconFormatFree(formatp *format);
DECLSPEC_IMPORT void BeaconFormatAppend(formatp *format, char *text, int len);
DECLSPEC_IMPORT void BeaconFormatPrintf(formatp *format, char *fmt, ...);
DECLSPEC_IMPORT char *BeaconFormatToString(formatp *format, int *size);
DECLSPEC_IMPORT void BeaconFormatInt(formatp *format, int value);

DECLSPEC_IMPORT BOOL BeaconIsAdmin(void);
DECLSPEC_IMPORT BOOL toWideChar(char *src, wchar_t *dst, int max);

DECLSPEC_IMPORT DWORD WINAPI KERNEL32$GetCurrentProcessId(void);

void go(char *args, int alen) {
    datap parser;
    BeaconDataParse(&parser, args, alen);

    int num = BeaconDataInt(&parser);
    short sval = BeaconDataShort(&parser);
    int str_len = 0;
    char *str = BeaconDataExtract(&parser, &str_len);

    formatp fmt;
    BeaconFormatAlloc(&fmt, 256);
    BeaconFormatPrintf(&fmt, "bof_pid=%lu num=%d short=%d str=%s admin=%d",
                       (unsigned long)KERNEL32$GetCurrentProcessId(),
                       num,
                       (int)sval,
                       str ? str : "(null)",
                       BeaconIsAdmin() ? 1 : 0);
    int out_len = 0;
    char *out = BeaconFormatToString(&fmt, &out_len);
    if (out && out_len > 0) {
        BeaconOutput(CALLBACK_OUTPUT, out, out_len);
    }
    BeaconFormatFree(&fmt);

    if (str) {
        wchar_t wbuf[64];
        if (toWideChar(str, wbuf, 64)) {
            BeaconPrintf(CALLBACK_OUTPUT, "\nwide_ok=%d\n", (int)(wbuf[0] != 0));
        }
    }
}
