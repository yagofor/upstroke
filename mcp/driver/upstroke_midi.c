/*
 * Upstroke MIDI port: one MIDI input, seen only by FL Studio.
 *
 * FL Studio runs a script only for a MIDI input, and the script has to be told
 * when there is work. This file is a classic Windows multimedia driver: a DLL
 * that Windows loads into programs that use MIDI. It is not a kernel driver.
 *
 * It does one thing. When the named event below is set, it reports one fixed
 * MIDI message (control change 119 on channel 16) to FL Studio. The event
 * carries no data, so nothing from outside can reach FL Studio through it.
 * In every program that is not FL Studio the driver refuses to load.
 *
 * No files, no registry, no network, and no memory shared with anyone.
 */
#define WIN32_LEAN_AND_MEAN
#define UNICODE
#include <windows.h>
#include <sddl.h>
#include <mmsystem.h>
#include <mmddk.h>

#define PORT_NAME L"Upstroke"
#define WAKE_EVENT L"Local\\UpstrokeMidiWake"
#define WAKE_MESSAGE 0x007F77BF

#ifndef MMSYSERR_NOTSUPPORTED
#define MMSYSERR_NOTSUPPORTED 8
#endif

/*
 * The program calls from its threads, and listen() runs in one of ours. The lock
 * guards open, closing, returning, started, begin and buffers. The rest is written before our thread
 * starts and after it has ended. The program is never called with the lock held.
 */
static CRITICAL_SECTION lock;
static struct {
    BOOL open, closing, started;
    int returning;           /* resets that are handing buffers back at the moment */
    MIDIOPENDESC desc;
    DWORD flags;
    DWORD begin;
    LPMIDIHDR buffers;       /* handed in by the program, returned on reset */
    HANDLE wake, stop, thread;
} port;

static BOOL is_open(void)
{
    EnterCriticalSection(&lock);
    BOOL open = port.open;
    LeaveCriticalSection(&lock);
    return open;
}

/* Starts or stops the messages. */
static void start(BOOL on)
{
    EnterCriticalSection(&lock);
    if (on)
        port.begin = GetTickCount();
    port.started = on && !port.closing;
    LeaveCriticalSection(&lock);
}

/* The programs the port exists for. The last one is our own test. */
static BOOL wanted_here(void)
{
    static const WCHAR *names[] = {L"FL64.exe", L"FL.exe", L"upstroke-porttest.exe"};
    WCHAR path[1024];
    DWORD n = GetModuleFileNameW(NULL, path, 1024);
    if (n == 0 || n >= 1024)
        return FALSE;
    WCHAR *name = path;
    for (WCHAR *p = path; *p; p++)
        if (*p == L'\\' || *p == L'/')
            name = p + 1;
    for (int i = 0; i < 3; i++)
        if (lstrcmpiW(name, names[i]) == 0)
            return TRUE;
    return FALSE;
}

static void report(const MIDIOPENDESC *to, DWORD flags, UINT message, DWORD_PTR a, DWORD_PTR b)
{
    DriverCallback(to->dwCallback, HIWORD(flags), (HDRVR)to->hMidi, message, to->dwInstance, a, b);
}

static DWORD WINAPI listen(LPVOID unused)
{
    HANDLE events[2] = {port.stop, port.wake};
    (void)unused;
    while (WaitForMultipleObjects(2, events, FALSE, INFINITE) == WAIT_OBJECT_0 + 1) {
        EnterCriticalSection(&lock);
        BOOL started = port.started;
        DWORD time = GetTickCount() - port.begin;
        LeaveCriticalSection(&lock);
        if (started)
            report(&port.desc, port.flags, MIM_DATA, WAKE_MESSAGE, time);
    }
    return 0;
}

/*
 * FL Studio may run as administrator while our program does not. The event must
 * still be reachable then: signed-in users may set it and wait for it, no more.
 */
static HANDLE wake_event(void)
{
    SECURITY_ATTRIBUTES sa = {sizeof sa, NULL, FALSE};
    HANDLE h = NULL;
    if (ConvertStringSecurityDescriptorToSecurityDescriptorW(L"D:(A;;GA;;;OW)(A;;0x100002;;;IU)S:(ML;;NW;;;ME)",
                                                             SDDL_REVISION_1, &sa.lpSecurityDescriptor, NULL)) {
        h = CreateEventW(&sa, FALSE, FALSE, WAKE_EVENT);
        LocalFree(sa.lpSecurityDescriptor);
    }
    return h ? h : CreateEventW(NULL, FALSE, FALSE, WAKE_EVENT);
}

static void close_handles(void)
{
    if (port.wake) CloseHandle(port.wake);
    if (port.stop) CloseHandle(port.stop);
    if (port.thread) CloseHandle(port.thread);
    port.wake = port.stop = port.thread = NULL;
}

static DWORD port_open(LPMIDIOPENDESC desc, DWORD flags)
{
    if (!desc)
        return MMSYSERR_INVALPARAM;
    EnterCriticalSection(&lock);
    BOOL taken = port.open;
    port.open = TRUE;
    if (!taken) {
        port.closing = FALSE;
        port.returning = 0;
        port.buffers = NULL;
    }
    LeaveCriticalSection(&lock);
    if (taken)
        return MMSYSERR_ALLOCATED;
    start(FALSE);
    port.desc = *desc;
    port.flags = flags;
    port.wake = wake_event();
    port.stop = CreateEventW(NULL, TRUE, FALSE, NULL);
    port.thread = port.wake && port.stop ? CreateThread(NULL, 0, listen, NULL, 0, NULL) : NULL;
    if (!port.thread) {
        close_handles();
        EnterCriticalSection(&lock);
        port.open = FALSE;
        LeaveCriticalSection(&lock);
        return MMSYSERR_NOMEM;
    }
    report(desc, flags, MIM_OPEN, 0, 0);
    return MMSYSERR_NOERROR;
}

static DWORD port_close(void)
{
    EnterCriticalSection(&lock);
    BOOL waiting = !port.open || port.closing || port.returning || port.buffers;
    if (!waiting) {
        port.closing = TRUE; /* from here on nobody else starts anything */
        port.started = FALSE;
    }
    LeaveCriticalSection(&lock);
    if (waiting)
        return MIDIERR_STILLPLAYING;
    SetEvent(port.stop);
    /* If the program is still busy with our last message, its thread needs the port. */
    if (WaitForSingleObject(port.thread, 3000) != WAIT_OBJECT_0) {
        EnterCriticalSection(&lock);
        port.closing = FALSE; /* the program may try again */
        LeaveCriticalSection(&lock);
        return MIDIERR_STILLPLAYING;
    }
    MIDIOPENDESC desc = port.desc;
    DWORD flags = port.flags;
    close_handles();
    EnterCriticalSection(&lock);
    port.open = FALSE;
    LeaveCriticalSection(&lock);
    report(&desc, flags, MIM_CLOSE, 0, 0);
    return MMSYSERR_NOERROR;
}

/* Long messages never arrive, but programs hand in buffers for them. */
static DWORD port_buffer(LPMIDIHDR h)
{
    if (!h || !h->lpData || !(h->dwFlags & MHDR_PREPARED))
        return MIDIERR_UNPREPARED;
    EnterCriticalSection(&lock);
    if (!port.open || port.closing || (h->dwFlags & MHDR_INQUEUE)) {
        LeaveCriticalSection(&lock);
        return MIDIERR_STILLPLAYING;
    }
    h->dwFlags = (h->dwFlags & ~MHDR_DONE) | MHDR_INQUEUE;
    h->dwBytesRecorded = 0;
    h->lpNext = NULL;
    LPMIDIHDR *end = &port.buffers;
    while (*end)
        end = &(*end)->lpNext;
    *end = h;
    LeaveCriticalSection(&lock);
    return MMSYSERR_NOERROR;
}

static DWORD port_reset(void)
{
    EnterCriticalSection(&lock);
    if (!port.open || port.closing) { /* there are no buffers any more */
        LeaveCriticalSection(&lock);
        return MMSYSERR_NOERROR;
    }
    port.started = FALSE;
    DWORD time = GetTickCount() - port.begin;
    LPMIDIHDR h = port.buffers;
    port.buffers = NULL;
    port.returning++; /* the port stays open until all of them are back */
    LeaveCriticalSection(&lock);
    while (h) {
        LPMIDIHDR next = h->lpNext;
        h->lpNext = NULL;
        h->dwFlags = (h->dwFlags & ~MHDR_INQUEUE) | MHDR_DONE;
        report(&port.desc, port.flags, MIM_LONGDATA, (DWORD_PTR)h, time);
        h = next;
    }
    EnterCriticalSection(&lock);
    port.returning--;
    LeaveCriticalSection(&lock);
    return MMSYSERR_NOERROR;
}

static DWORD port_caps(LPVOID to, DWORD size)
{
    MIDIINCAPSW caps;
    ZeroMemory(&caps, sizeof caps);
    caps.wMid = 0xFFFF; /* no registered maker */
    caps.wPid = 1;
    caps.vDriverVersion = 0x0100;
    lstrcpyW(caps.szPname, PORT_NAME);
    if (!to)
        return MMSYSERR_INVALPARAM;
    CopyMemory(to, &caps, size < sizeof caps ? size : sizeof caps);
    return MMSYSERR_NOERROR;
}

__declspec(dllexport) DWORD WINAPI midMessage(UINT id, UINT message, DWORD_PTR user, DWORD_PTR a, DWORD_PTR b)
{
    if (message == DRVM_INIT || message == DRVM_EXIT || message == DRVM_ENABLE || message == DRVM_DISABLE)
        return MMSYSERR_NOERROR;
    if (message == MIDM_GETNUMDEVS)
        return 1;
    if (id != 0)
        return MMSYSERR_BADDEVICEID;
    if (message == MIDM_GETDEVCAPS)
        return port_caps((LPVOID)a, (DWORD)b);
    if (message == MIDM_OPEN) {
        if (user)
            *(DWORD_PTR *)user = 1;
        return port_open((LPMIDIOPENDESC)a, (DWORD)b);
    }
    if (message == MIDM_PREPARE || message == MIDM_UNPREPARE)
        return MMSYSERR_NOTSUPPORTED; /* Windows does it itself then */
    if (!is_open())
        return message == MIDM_CLOSE || message == MIDM_START || message == MIDM_STOP ||
               message == MIDM_RESET || message == MIDM_ADDBUFFER ? MMSYSERR_INVALHANDLE : MMSYSERR_NOTSUPPORTED;
    switch (message) {
    case MIDM_CLOSE:
        return port_close();
    case MIDM_ADDBUFFER:
        return port_buffer((LPMIDIHDR)a);
    case MIDM_START:
        start(TRUE);
        return MMSYSERR_NOERROR;
    case MIDM_STOP:
        start(FALSE);
        return MMSYSERR_NOERROR;
    case MIDM_RESET:
        return port_reset();
    }
    return MMSYSERR_NOTSUPPORTED;
}

__declspec(dllexport) LRESULT WINAPI DriverProc(DWORD_PTR id, HDRVR driver, UINT message, LPARAM a, LPARAM b)
{
    switch (message) {
    case DRV_LOAD:
        return wanted_here(); /* 0 makes Windows unload the DLL again */
    case DRV_FREE:
    case DRV_OPEN:
    case DRV_CLOSE:
    case DRV_ENABLE:
    case DRV_DISABLE:
        return 1;
    case DRV_QUERYCONFIGURE:
        return 0;
    }
    return DefDriverProc(id, driver, message, a, b);
}

BOOL WINAPI DllMain(HINSTANCE self, DWORD reason, LPVOID unused)
{
    if (reason == DLL_PROCESS_ATTACH) {
        DisableThreadLibraryCalls(self);
        InitializeCriticalSection(&lock);
    } else if (reason == DLL_PROCESS_DETACH && unused == NULL) { /* not while the whole program ends */
        DeleteCriticalSection(&lock);
    }
    return TRUE;
}
