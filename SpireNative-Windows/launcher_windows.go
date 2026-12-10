package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type runningBackend struct {
	job  windows.Handle
	done <-chan error
}

func (b *runningBackend) close() {
	_ = windows.CloseHandle(b.job)
	select {
	case <-b.done:
	case <-time.After(2 * time.Second):
	}
}

func startBackend(runtime string) (*runningBackend, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			_ = windows.CloseHandle(job)
		}
	}()
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, err
	}
	cmd := exec.Command(filepath.Join(runtime, "game_pilot.exe"), filepath.Join(runtime, "raw_pilot.exe"), "--all-characters")
	cmd.Dir = runtime
	cmd.Env = append(os.Environ(), "SPIRENATIVE_WAIT_FOR_LAUNCHER=1")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	gate, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer gate.Close()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() {
		if !success {
			_ = cmd.Process.Kill()
		}
	}()
	handle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return nil, err
	}
	err = windows.AssignProcessToJobObject(job, handle)
	_ = windows.CloseHandle(handle)
	if err != nil {
		return nil, err
	}
	if _, err := gate.Write([]byte{1}); err != nil {
		return nil, err
	}
	_ = gate.Close()
	deadline := time.Now().Add(22 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			return nil, fmt.Errorf("原生推理服务提前退出（%v）。", err)
		default:
		}
		if probeBackend(inferenceAddress) == compatible {
			success = true
			return &runningBackend{job: job, done: done}, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, errors.New("原生推理服务启动超时。")
}

func steamRoots() []string {
	var roots []string
	for _, key := range []struct {
		root   registry.Key
		access uint32
	}{
		{registry.CURRENT_USER, registry.QUERY_VALUE},
		{registry.LOCAL_MACHINE, registry.QUERY_VALUE | registry.WOW64_32KEY},
		{registry.LOCAL_MACHINE, registry.QUERY_VALUE | registry.WOW64_64KEY},
	} {
		k, err := registry.OpenKey(key.root, `Software\Valve\Steam`, key.access)
		if err != nil {
			continue
		}
		for _, value := range []string{"SteamPath", "InstallPath"} {
			path, _, err := k.GetStringValue(value)
			if err == nil && filepath.IsAbs(path) {
				roots = append(roots, filepath.Clean(path))
			}
		}
		_ = k.Close()
	}
	for _, variable := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		if dir := os.Getenv(variable); filepath.IsAbs(dir) {
			roots = append(roots, filepath.Join(dir, "Steam"))
		}
	}
	return roots
}

func findSteamGame(userData string) (string, installation, error) {
	var lastError error
	foundSteam := false
	for _, root := range steamRoots() {
		steam := filepath.Join(root, "steam.exe")
		if !regular(steam) {
			continue
		}
		foundSteam = true
		game, err := findGame(root, userData)
		if err == nil {
			return steam, game, nil
		}
		if !errors.Is(err, errGameMissing) {
			lastError = err
		}
	}
	if lastError != nil {
		return "", installation{}, lastError
	}
	if foundSteam {
		return "", installation{}, errGameMissing
	}
	return "", installation{}, errors.New("找不到 Steam。请先安装或启动 Steam。")
}

func gameIsRunning() (bool, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(snapshot)
	var process windows.ProcessEntry32
	process.Size = uint32(unsafe.Sizeof(process))
	for err := windows.Process32First(snapshot, &process); ; err = windows.Process32Next(snapshot, &process) {
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if strings.EqualFold(windows.UTF16ToString(process.ExeFile[:]), gameExecutable) {
			return true, nil
		}
	}
}

func verifyWindowsLoader(runtime string) error {
	handle, err := windows.LoadLibraryEx(filepath.Join(runtime, "onnxruntime.dll"), 0,
		windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return fmt.Errorf("无法加载 ONNX Runtime（%v）。请确认已安装 Microsoft Visual C++ v14 x64 运行库。\n"+
			"https://learn.microsoft.com/en-us/cpp/windows/latest-supported-vc-redist/", err)
	}
	return windows.FreeLibrary(handle)
}

func launch() error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	root := filepath.Dir(executable)
	runtime := filepath.Join(root, "Runtime")
	if err := verifyRuntime(runtime); err != nil {
		return fmt.Errorf("程序包不完整。%w", err)
	}
	appData, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	steam, game, err := findSteamGame(filepath.Join(appData, "SpireAdvisor"))
	if err != nil {
		return err
	}
	action, err := inspectAdvisor(game)
	if err != nil {
		return err
	}
	status := probeBackend(inferenceAddress)
	if status == occupied {
		return errors.New("本地端口 47800 已被其他推理服务占用。请关闭原服务后重试。")
	}
	if status == free {
		if err := verifyWindowsLoader(runtime); err != nil {
			return err
		}
	}
	if len(os.Args) == 2 && os.Args[1] == "--check" {
		setupNames := [...]string{"ready", "install", "createSettings", "updateSettings"}
		fmt.Printf("steam installed\ngame %s\nmod %s\nnative models %d\nbackend %s\n",
			gameVersion, setupNames[action], len(roleFlags), status)
		return nil
	}

	next := bufio.NewReader(os.Stdin)
	allowUpdate := false
	if action != ready {
		running, err := gameIsRunning()
		if err != nil {
			return err
		}
		if running {
			return errGameRunning
		}
	}
	if action == updateSettings {
		fmt.Print("SpireAdvisor 正在使用另一套推理连接。输入 Y 并按回车备份配置、切换到本机后端。 ")
		answer, _ := next.ReadString('\n')
		allowUpdate = strings.EqualFold(strings.TrimSpace(answer), "y")
		if !allowUpdate {
			return nil
		}
	}
	if status == free {
		fmt.Println("正在预热原生推理服务……")
		backend, err := startBackend(runtime)
		if err != nil {
			return err
		}
		defer backend.close()
	}
	running, err := gameIsRunning()
	if err != nil {
		return err
	}
	result, err := prepareAdvisor(game, filepath.Join(root, "Mod", "SpireAdvisor"), running, allowUpdate)
	if err != nil {
		return err
	}
	if result == updateSettings && !allowUpdate {
		return errors.New("SpireAdvisor 的连接配置发生变化，请重新打开启动器。")
	}
	start := exec.Command(steam, "-applaunch", gameID)
	start.Dir = filepath.Dir(steam)
	if err := start.Start(); err != nil {
		return fmt.Errorf("无法通过 Steam 打开游戏。%w", err)
	}
	_ = start.Process.Release()
	fmt.Println("SpireNative 已就绪。进入标准单人，SpireAdvisor 会自动匹配角色模型。")
	if result == install || result == createSettings {
		fmt.Println("首次安装时，请在游戏设置中启用 SpireAdvisor 并按提示重启游戏。")
	}
	if status == free {
		fmt.Print("请保持这个窗口打开。按回车可停止推理服务。")
		_, _ = next.ReadString('\n')
	}
	return nil
}

func main() {
	if len(os.Args) == 1 {
		fmt.Println("SpireNative · Windows x64")
		fmt.Println("正在核对 Steam 安装和六角色模型……")
	}
	if err := launch(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		info, _ := os.Stdin.Stat()
		if len(os.Args) == 1 && info != nil && info.Mode()&os.ModeCharDevice != 0 {
			fmt.Print("按回车关闭窗口。")
			_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		}
		os.Exit(1)
	}
}
