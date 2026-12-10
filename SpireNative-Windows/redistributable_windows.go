package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func loadONNXRuntime(runtime string) error {
	handle, err := windows.LoadLibraryEx(filepath.Join(runtime, "onnxruntime.dll"), 0,
		windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return err
	}
	return windows.FreeLibrary(handle)
}

func ensureWindowsLoader(runtime string, checkOnly bool) error {
	err := loadONNXRuntime(runtime)
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, windows.ERROR_MOD_NOT_FOUND) && !errors.Is(err, windows.ERROR_PROC_NOT_FOUND):
		return fmt.Errorf("无法加载 ONNX Runtime。%w", err)
	case checkOnly:
		return fmt.Errorf("无法加载 ONNX Runtime。启动 SpireNative.exe 可安装所需的微软 VC++ x64 运行库。%w", err)
	}

	fmt.Println("正在从微软下载 Visual C++ x64 运行库……")
	dir, err := os.MkdirTemp("", "SpireNative-vcredist-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	installer, err := downloadVCInstaller(dir)
	if err != nil {
		return fmt.Errorf("无法获取微软运行库。%w\n%s", err, vcHelpURL)
	}
	fmt.Println("请在微软安装窗口中确认安装。Windows 可能会请求管理员授权。")
	if err := runVCInstaller(installer); err != nil {
		return err
	}
	if err := loadONNXRuntime(runtime); err != nil {
		return fmt.Errorf("安装完成后仍无法加载 ONNX Runtime。%w\n%s", err, vcHelpURL)
	}
	return nil
}

// SHELLEXECUTEINFOW. The process handle returned by the shell lets the
// launcher wait for the installer even when Windows elevates it.
type shellExecuteInfo struct {
	size        uint32
	mask        uint32
	window      windows.HWND
	verb        *uint16
	file        *uint16
	parameters  *uint16
	directory   *uint16
	show        int32
	instance    windows.Handle
	idList      unsafe.Pointer
	className   *uint16
	classKey    windows.Handle
	hotKey      uint32
	iconMonitor windows.Handle
	process     windows.Handle
}

func runVCInstaller(path string) error {
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	const noCloseProcess = 0x40
	const noAsync = 0x100
	info := shellExecuteInfo{
		mask:       noCloseProcess | noAsync,
		file:       file,
		verb:       windows.StringToUTF16Ptr("open"),
		parameters: windows.StringToUTF16Ptr("/install /norestart"),
		show:       windows.SW_SHOWNORMAL,
	}
	info.size = uint32(unsafe.Sizeof(info))
	execute := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
	started, _, err := execute.Call(uintptr(unsafe.Pointer(&info)))
	if started == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return errors.New("已取消微软运行库安装。")
		}
		return fmt.Errorf("无法打开微软运行库安装程序。%w", err)
	}
	if info.process == 0 {
		return errors.New("Windows 未返回安装程序进程。")
	}
	defer windows.CloseHandle(info.process)
	status, err := windows.WaitForSingleObject(info.process, windows.INFINITE)
	if err != nil || status != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("等待微软运行库安装程序结束失败（%d，%v）。", status, err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.process, &code); err != nil {
		return err
	}
	switch code {
	case 0:
		return nil
	case uint32(windows.ERROR_SUCCESS_REBOOT_REQUIRED), uint32(windows.ERROR_SUCCESS_REBOOT_INITIATED):
		return errors.New("微软运行库已安装。请重启 Windows 后再打开 SpireNative。")
	case uint32(windows.ERROR_INSTALL_USEREXIT), uint32(windows.ERROR_CANCELLED), 0x80070642, 0x800704c7:
		return errors.New("已取消微软运行库安装。")
	default:
		return fmt.Errorf("微软运行库安装退出，错误码 0x%08X。\n%s", code, vcHelpURL)
	}
}
