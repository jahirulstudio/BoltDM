//go:build windows

package main

import (
	"syscall"
	"time"
	"unsafe"
)

func fixWindowStyle() {
	user32 := syscall.NewLazyDLL("user32.dll")
	find := user32.NewProc("FindWindowW")
	getLong := user32.NewProc("GetWindowLongW")
	setLong := user32.NewProc("SetWindowLongW")
	setPos := user32.NewProc("SetWindowPos")
	title, _ := syscall.UTF16PtrFromString("BoltDM — Download Manager")
	for i := 0; i < 50; i++ {
		hwnd, _, _ := find.Call(0, uintptr(unsafe.Pointer(title)))
		if hwnd != 0 {
			style, _, _ := getLong.Call(hwnd, uintptr(^uintptr(15))) // GWL_STYLE -16
			style &^= 0x00010000 // WS_MAXIMIZEBOX
			style &^= 0x00040000 // WS_THICKFRAME
			setLong.Call(hwnd, uintptr(^uintptr(15)), style)
			setPos.Call(hwnd, 0, 0, 0, 900, 640, 0x0002|0x0004|0x0020) // NOMOVE|NOZORDER|FRAMECHANGED
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}
