//go:build windows

package main

import (
	"testing"
	"unsafe"
)

// O Shell_NotifyIconW confere o cbSize: a estrutura precisa ter o tamanho do NOTIFYICONDATAW do x64 (976 bytes).
func TestNotifyIconDataTemOTamanhoDoWindows(t *testing.T) {
	if n := unsafe.Sizeof(notifyIconData{}); n != 976 {
		t.Fatalf("notifyIconData tem %d bytes, o NOTIFYICONDATAW do x64 tem 976", n)
	}
}
