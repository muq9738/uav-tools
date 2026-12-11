//go:build windows

package terra

import (
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// findTerra returns the DJI Terra Electron main process (DJIBrowser.exe started by DJITerra.exe)
// and its executable, whose bundled Node runtime runs bridge.js.
func findTerra() (int, string, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, "", err
	}
	defer windows.CloseHandle(snap)
	names := map[uint32]string{}
	parents := map[uint32]uint32{}
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		names[entry.ProcessID] = strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		parents[entry.ProcessID] = entry.ParentProcessID
	}
	for pid, name := range names {
		if name != "djibrowser.exe" || names[parents[pid]] != "djiterra.exe" {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			return 0, "", err
		}
		buf := make([]uint16, windows.MAX_LONG_PATH)
		size := uint32(len(buf))
		err = windows.QueryFullProcessImageName(h, 0, &buf[0], &size)
		windows.CloseHandle(h)
		if err != nil {
			return 0, "", err
		}
		return int(pid), windows.UTF16ToString(buf[:size]), nil
	}
	return 0, "", errors.New("DJI Terra 未运行，请先在当前 Windows 会话中启动 Terra 并登录")
}
