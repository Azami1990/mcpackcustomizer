package webui

import "syscall"

// drives lists the drive letters in use. It asks for the letters only, so a
// disconnected network drive cannot make it hang.
func drives() []string {
	mask, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetLogicalDrives").Call()
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<i) != 0 {
			out = append(out, string(rune('A'+i))+`:\`)
		}
	}
	return out
}
