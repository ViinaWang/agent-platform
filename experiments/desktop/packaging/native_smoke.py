#!/usr/bin/env python3
"""Observe an actual window of this process only, if the hosted desktop permits."""
import ctypes as c
import subprocess
import sys
import time

TITLE = "Personal Agent - Home"


def windows(pid):
    from ctypes import wintypes as w
    user = c.windll.user32
    user.GetWindowThreadProcessId.argtypes = [w.HWND, c.POINTER(w.DWORD)]
    user.IsWindowVisible.argtypes = [w.HWND]
    user.GetWindowTextW.argtypes = [w.HWND, w.LPWSTR, c.c_int]
    found = False
    callback = c.WINFUNCTYPE(w.BOOL, w.HWND, w.LPARAM)

    @callback
    def visit(hwnd, _):
        nonlocal found
        owner = w.DWORD()
        user.GetWindowThreadProcessId(hwnd, c.byref(owner))
        if owner.value == pid and user.IsWindowVisible(hwnd):
            title = c.create_unicode_buffer(256)
            user.GetWindowTextW(hwnd, title, len(title))
            found |= title.value == TITLE
        return True

    user.EnumWindows(visit, 0)
    return found


def darwin(pid):
    cg = c.CDLL("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
    cf = c.CDLL("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
    ptr = c.c_void_p
    cg.CGWindowListCopyWindowInfo.argtypes = [c.c_uint32, c.c_uint32]
    cg.CGWindowListCopyWindowInfo.restype = ptr
    cf.CFArrayGetCount.argtypes = [ptr]
    cf.CFArrayGetCount.restype = c.c_long
    cf.CFArrayGetValueAtIndex.argtypes = [ptr, c.c_long]
    cf.CFArrayGetValueAtIndex.restype = ptr
    cf.CFDictionaryGetValue.argtypes = [ptr, ptr]
    cf.CFDictionaryGetValue.restype = ptr
    cf.CFNumberGetValue.argtypes = [ptr, c.c_long, ptr]
    cf.CFNumberGetValue.restype = c.c_bool
    cf.CFRelease.argtypes = [ptr]

    def number(row, field):
        key = ptr.in_dll(cg, field)
        obj = cf.CFDictionaryGetValue(row, key)
        value = c.c_int64()
        if obj and cf.CFNumberGetValue(obj, 4, c.byref(value)):
            return value.value
        return None

    # On-screen only, exclude desktop elements. No screen capture or grants.
    ref = cg.CGWindowListCopyWindowInfo(1 | 16, 0)
    if not ref:
        return False
    try:
        for i in range(cf.CFArrayGetCount(ref)):
            row = cf.CFArrayGetValueAtIndex(ref, i)
            if number(row, "kCGWindowOwnerPID") == pid and number(row, "kCGWindowLayer") == 0:
                return True
        return False
    finally:
        cf.CFRelease(ref)


def main():
    executable, cwd = sys.argv[1:]
    test = windows if sys.platform == "win32" else darwin
    proc = subprocess.Popen([executable], cwd=cwd)
    try:
        until = time.monotonic() + 10
        while time.monotonic() < until:
            if proc.poll() is not None:
                raise SystemExit(f"packaged process exited before window: {proc.returncode}")
            if test(proc.pid):
                if sys.platform == "win32":
                    print("observed extracted no-argument native window titled Personal Agent - Home")
                else:
                    print("observed extracted no-argument native on-screen window (title not verified)")
                return
            time.sleep(0.2)
        raise SystemExit("no app window observed on the hosted desktop")
    finally:
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=3)
            except subprocess.TimeoutExpired:
                proc.kill()
        proc.wait(timeout=3)


if __name__ == "__main__":
    main()
