/* Test for the MIDI port: uses it the way a music program does.
 * Build as upstroke-porttest.exe; under any other name the port must be invisible. */
#include <windows.h>
#include <mmsystem.h>
#include <mmddk.h>
#include <stdio.h>

static volatile LONG got, wrong, returned;

static void CALLBACK on_midi(HMIDIIN h, UINT msg, DWORD_PTR user, DWORD_PTR a, DWORD_PTR b)
{
    (void)h; (void)user; (void)b;
    if (msg == MIM_DATA) InterlockedIncrement((a & 0xFFFFFF) == 0x7F77BF ? &got : &wrong);
    if (msg == MIM_LONGDATA) InterlockedIncrement(&returned);
}

/* Closing while a reset still hands buffers back. Windows may keep these two apart, so
 * the driver is called directly. */
typedef DWORD (WINAPI *driver_message)(UINT, UINT, DWORD_PTR, DWORD_PTR, DWORD_PTR);
static driver_message driver;
static volatile LONG back, closed, late;

static void CALLBACK on_race(HMIDIIN h, UINT msg, DWORD_PTR user, DWORD_PTR a, DWORD_PTR b)
{
    (void)h; (void)user; (void)a; (void)b;
    if (msg == MIM_LONGDATA) {
        Sleep(1);
        if (closed) InterlockedIncrement(&late);
        InterlockedIncrement(&back);
    }
    if (msg == MIM_CLOSE) InterlockedIncrement(&closed);
}

static DWORD WINAPI reset(LPVOID unused)
{
    (void)unused;
    driver(0, MIDM_RESET, 1, 0, 0);
    return 0;
}

static int race(void)
{
    HMODULE dll = GetModuleHandleW(L"upstroke_midi.dll");
    driver = dll ? (driver_message)(void *)GetProcAddress(dll, "midMessage") : NULL;
    if (!driver) { printf("race: no driver\n"); return 4; }
    for (int round = 0; round < 100; round++) {
        MIDIOPENDESC desc = {0};
        MIDIHDR hdr[3];
        char data[16];
        DWORD_PTR user = 0;
        desc.dwCallback = (DWORD_PTR)on_race;
        back = closed = 0;
        DWORD r = driver(0, MIDM_OPEN, (DWORD_PTR)&user, (DWORD_PTR)&desc, CALLBACK_FUNCTION);
        if (r) { printf("race: open %lu in round %d\n", r, round); return 4; }
        for (int i = 0; i < 3; i++) {
            ZeroMemory(&hdr[i], sizeof hdr[i]);
            hdr[i].lpData = data;
            hdr[i].dwBufferLength = sizeof data;
            hdr[i].dwFlags = MHDR_PREPARED;
            driver(0, MIDM_ADDBUFFER, user, (DWORD_PTR)&hdr[i], sizeof hdr[i]);
        }
        HANDLE t = CreateThread(NULL, 0, reset, NULL, 0, NULL);
        for (int i = 0; i < 2000 && (r = driver(0, MIDM_CLOSE, user, 0, 0)) != 0; i++) Sleep(0);
        for (int i = 0; i < 2000 && r; i++) { Sleep(1); r = driver(0, MIDM_CLOSE, user, 0, 0); }
        WaitForSingleObject(t, INFINITE);
        CloseHandle(t);
        if (r || back != 3 || closed != 1 || late) {
            printf("race: round %d, close %lu, buffers back %ld, closed %ld, late %ld\n", round, r, back, closed, late);
            return 4;
        }
    }
    printf("race: ok\n");
    return 0;
}

int main(int argc, char **argv)
{
    int found = -1, want = argc > 1 ? atoi(argv[1]) : 0;
    UINT n = midiInGetNumDevs();
    for (UINT i = 0; i < n; i++) {
        MIDIINCAPSW c;
        if (midiInGetDevCapsW(i, &c, sizeof c) == 0) {
            printf("input %u: %ls\n", i, c.szPname);
            if (lstrcmpW(c.szPname, L"Upstroke") == 0) found = i;
        }
    }
    printf("inputs %u, port %s\n", n, found < 0 ? "not found" : "found");
    fflush(stdout);
    if (want == 0) return found < 0 ? 0 : 1;
    if (found < 0) return 1;
    for (int round = 0; round < 2; round++) {
        HMIDIIN h, second;
        MIDIHDR hdr[2];
        char data[2][256];
        got = returned = 0;
        MMRESULT r = midiInOpen(&h, found, (DWORD_PTR)on_midi, 0, CALLBACK_FUNCTION);
        if (r) { printf("open: %u\n", r); return 2; }
        if (midiInOpen(&second, found, (DWORD_PTR)on_midi, 0, CALLBACK_FUNCTION) == 0) { printf("opened twice\n"); return 2; }
        for (int i = 0; i < 2; i++) {
            ZeroMemory(&hdr[i], sizeof hdr[i]);
            hdr[i].lpData = data[i];
            hdr[i].dwBufferLength = sizeof data[i];
            r = midiInPrepareHeader(h, &hdr[i], sizeof hdr[i]);
            if (!r) r = midiInAddBuffer(h, &hdr[i], sizeof hdr[i]);
            if (r) { printf("buffer: %u\n", r); return 2; }
        }
        if ((r = midiInStart(h))) { printf("start: %u\n", r); return 2; }
        printf("listening\n");
        fflush(stdout);
        for (int i = 0; i < 1000 && got < want; i++) Sleep(10);
        r = midiInReset(h);
        for (int i = 0; i < 2; i++) midiInUnprepareHeader(h, &hdr[i], sizeof hdr[i]);
        MMRESULT c = midiInClose(h);
        printf("round %d: messages %ld, wrong %ld, buffers returned %ld, reset %u, close %u\n", round, got, wrong, returned, r, c);
        fflush(stdout);
        if (got < want || wrong || returned != 2 || r || c) return 3;
    }
    return race();
}
