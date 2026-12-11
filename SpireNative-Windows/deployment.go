package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	gameID            = "2868840"
	workshopID        = "3845124339"
	gameExecutable    = "SlayTheSpire2.exe"
	gameVersion       = "v0.115.0"
	advisorVersion    = "1.9.0"
	inferenceAddress  = "127.0.0.1:47800"
	advisorConfigName = "SpireAdvisor.config.json"
)

var roleFlags = map[string]int{
	"IRONCLAD": 16775963, "SILENT": 795, "DEFECT": 6939,
	"REGENT": 16775963, "NECROBINDER": 16775963, "FOOL": 16775963,
}

type installation struct {
	dir      string
	workshop string
	userData string
}

func (g installation) localMod() string {
	return filepath.Join(g.dir, "mods", "SpireAdvisor")
}

func (g installation) modAndConfig() (string, string) {
	if g.workshop != "" {
		local := filepath.Join(g.workshop, advisorConfigName)
		if exists(local) {
			return g.workshop, local
		}
		return g.workshop, filepath.Join(g.userData, advisorConfigName)
	}
	dir := g.localMod()
	return dir, filepath.Join(dir, advisorConfigName)
}

type setup int

const (
	ready setup = iota
	install
	createSettings
	updateSettings
	upgradeMod
)

var (
	errGameMissing      = errors.New("在 Steam 游戏库中找不到《杀戮尖塔 2》。")
	errGameRunning      = errors.New("请退出游戏，再打开 SpireNative 安装 Mod 或修改连接。")
	errDuplicateAdvisor = errors.New("检测到本地和创意工坊两份 SpireAdvisor。请保留一份后重试。")
)

func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func regular(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func decodeJSON(path string, dest any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), dest)
}

func vdfValues(data []byte, key string) []string {
	reader := regexp.MustCompile(`(?mi)^\s*"` + regexp.QuoteMeta(key) + `"[ \t]+"((?:\\.|[^"\\])*)"[ \t]*\r?$`)
	unescape := strings.NewReplacer(`\\`, `\`, `\"`, `"`)
	var values []string
	for _, match := range reader.FindAllSubmatch(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), -1) {
		values = append(values, unescape.Replace(string(match[1])))
	}
	return values
}

func steamLibraries(root string) []string {
	libraries := []string{root}
	data, _ := os.ReadFile(filepath.Join(root, "steamapps", "libraryfolders.vdf"))
	seen := map[string]bool{strings.ToLower(filepath.Clean(root)): true}
	for _, path := range vdfValues(data, "path") {
		clean := strings.ToLower(filepath.Clean(path))
		if filepath.IsAbs(path) && !seen[clean] {
			seen[clean] = true
			libraries = append(libraries, filepath.Clean(path))
		}
	}
	return libraries
}

func findGame(steamRoot, userData string) (installation, error) {
	libraries := steamLibraries(steamRoot)
	var mismatch string
	for _, root := range libraries {
		apps := filepath.Join(root, "steamapps")
		manifest, err := os.ReadFile(filepath.Join(apps, "appmanifest_"+gameID+".acf"))
		if err != nil {
			continue
		}
		names := vdfValues(manifest, "installdir")
		if len(names) == 0 || names[0] == "" || names[0] == "." || names[0] == ".." || strings.ContainsAny(names[0], `/\:`) {
			continue
		}
		dir := filepath.Join(apps, "common", names[0])
		if !regular(filepath.Join(dir, gameExecutable)) {
			continue
		}
		var release struct{ Version string }
		if err := decodeJSON(filepath.Join(dir, "release_info.json"), &release); err != nil {
			return installation{}, fmt.Errorf("无法读取游戏版本。%w", err)
		}
		if release.Version != gameVersion && release.Version != strings.TrimPrefix(gameVersion, "v") {
			mismatch = release.Version
			continue
		}
		return installation{dir: dir, workshop: findWorkshop(libraries), userData: userData}, nil
	}
	if mismatch != "" {
		return installation{}, fmt.Errorf("游戏版本为 %s。此版本仅支持 %s。", mismatch, gameVersion)
	}
	return installation{}, errGameMissing
}

func isAdvisor(path string) bool {
	return advisorAtVersion(path, advisorVersion)
}

func advisorAtVersion(path, version string) bool {
	dir, err := os.Lstat(path)
	if err != nil || !dir.IsDir() {
		return false
	}
	var manifest struct{ ID, Version string }
	return regular(filepath.Join(path, "SpireAdvisor.dll")) &&
		decodeJSON(filepath.Join(path, "SpireAdvisor.json"), &manifest) == nil &&
		manifest.ID == "SpireAdvisor" && manifest.Version == version
}

func findWorkshop(libraries []string) string {
	var incomplete string
	for _, root := range libraries {
		item := filepath.Join(root, "steamapps", "workshop", "content", gameID, workshopID)
		if !exists(item) {
			continue
		}
		for _, path := range []string{item, filepath.Join(item, "SpireAdvisor")} {
			if isAdvisor(path) {
				return path
			}
		}
		incomplete = item
	}
	return incomplete
}

func inspectAdvisor(g installation) (setup, error) {
	dir, config := g.modAndConfig()
	if g.workshop != "" && exists(g.localMod()) {
		return ready, errDuplicateAdvisor
	}
	if g.workshop == "" && !exists(dir) {
		return install, nil
	}
	if !isAdvisor(dir) {
		if g.workshop == "" && advisorAtVersion(dir, "1.8.0") {
			return upgradeMod, nil
		}
		return ready, fmt.Errorf("安装中的 SpireAdvisor 不完整或版本不符。需要 SpireAdvisor %s。", advisorVersion)
	}
	if !exists(config) {
		return createSettings, nil
	}
	var settings struct {
		Host *string `json:"server_host"`
		Port *int    `json:"server_port"`
		Auto *bool   `json:"auto_manage_server"`
	}
	if err := decodeJSON(config, &settings); err != nil {
		return ready, fmt.Errorf("无法读取 SpireAdvisor 配置。%w", err)
	}
	local := settings.Host == nil || *settings.Host == "127.0.0.1" || strings.EqualFold(*settings.Host, "localhost")
	port := settings.Port == nil || *settings.Port == 47800
	if local && port && settings.Auto != nil && !*settings.Auto {
		return ready, nil
	}
	return updateSettings, nil
}

func nativeSettings(settings map[string]json.RawMessage) ([]byte, error) {
	if settings == nil {
		settings = make(map[string]json.RawMessage)
	}
	settings["server_host"] = json.RawMessage(`"127.0.0.1"`)
	settings["server_port"] = json.RawMessage(`47800`)
	settings["auto_manage_server"] = json.RawMessage(`false`)
	return json.MarshalIndent(settings, "", "  ")
}

func copyMod(source, target string) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		dest := filepath.Join(target, relative)
		if entry.IsDir() {
			return os.Mkdir(dest, 0755)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("Mod 包含非普通文件 %s", relative)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dest, data, 0644)
	})
}

func prepareAdvisor(g installation, source string, gameRunning bool, approved setup) (setup, error) {
	action, err := inspectAdvisor(g)
	if err != nil || action == ready {
		return action, err
	}
	if gameRunning {
		return action, errGameRunning
	}
	dir, config := g.modAndConfig()
	switch action {
	case install, upgradeMod:
		if action == upgradeMod && approved != upgradeMod {
			return action, nil
		}
		if !isAdvisor(source) {
			return action, fmt.Errorf("程序包缺少 SpireAdvisor %s。", advisorVersion)
		}
		if err := os.MkdirAll(filepath.Dir(dir), 0755); err != nil {
			return action, err
		}
		staged, err := os.MkdirTemp(g.dir, ".spirenative-install-")
		if err != nil {
			return action, err
		}
		defer os.RemoveAll(staged)
		if err := copyMod(source, staged); err != nil {
			return action, err
		}
		var settings map[string]json.RawMessage
		if action == upgradeMod && exists(config) {
			if info, err := os.Lstat(config); err != nil || !info.Mode().IsRegular() {
				return action, fmt.Errorf("无法更新配置 %s", config)
			}
			if err := decodeJSON(config, &settings); err != nil {
				return action, err
			}
		}
		data, err := nativeSettings(settings)
		if err != nil {
			return action, err
		}
		if err := os.WriteFile(filepath.Join(staged, advisorConfigName), data, 0600); err != nil {
			return action, err
		}
		if action == install {
			return action, os.Rename(staged, dir)
		}
		backup, err := os.MkdirTemp(g.dir, ".spirenative-mod-backup-")
		if err != nil {
			return action, err
		}
		defer os.Remove(backup) // Removes only an empty backup directory.
		previous := filepath.Join(backup, "SpireAdvisor")
		if err := os.Rename(dir, previous); err != nil {
			return action, err
		}
		if err := os.Rename(staged, dir); err != nil {
			if restore := os.Rename(previous, dir); restore != nil {
				return action, fmt.Errorf("更新失败，旧 Mod 已备份至 %s：%w", previous, errors.Join(err, restore))
			}
			return action, err
		}
		fmt.Printf("旧 Mod 已备份至 %s\n", previous)
		return action, nil
	case createSettings:
		if err := os.MkdirAll(filepath.Dir(config), 0755); err != nil {
			return action, err
		}
		data, err := nativeSettings(nil)
		if err != nil {
			return action, err
		}
		return action, writeConfig(config, data, false)
	case updateSettings:
		if approved == updateSettings {
			return action, updateConfig(config)
		}
	}
	return action, nil
}

func writeConfig(path string, contents []byte, replace bool) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".spirenative-settings-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(contents); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if !replace && exists(path) {
		return fmt.Errorf("配置已存在 %s", path)
	}
	return os.Rename(file.Name(), path)
}

func updateConfig(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("无法更新配置 %s", path)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimPrefix(original, []byte{0xef, 0xbb, 0xbf}), &settings); err != nil {
		return err
	}
	updated, err := nativeSettings(settings)
	if err != nil {
		return err
	}
	backup, err := os.CreateTemp(filepath.Dir(path), "SpireAdvisor.config.*.backup")
	if err != nil {
		return err
	}
	_, writeErr := backup.Write(original)
	if err := errors.Join(writeErr, backup.Close()); err != nil {
		return err
	}
	return writeConfig(path, updated, true)
}

func verifyRuntime(runtime string) error {
	files := []string{"game_pilot.exe", "raw_pilot.exe", "onnxruntime.dll", "onnxruntime_providers_shared.dll", "selftest.obs",
		"vocab/vocab.json", "vocab/removal-ratings.json"}
	var compactAssets []string
	for role := range roleFlags {
		name := strings.ToLower(role)
		files = append(files, name+"-fp32.onnx")
		compactAssets = append(compactAssets, name+"-small-fp32.onnx", name+"-fp32.weights")
	}
	data, err := os.ReadFile(filepath.Join(runtime, "SHA256SUMS"))
	if err != nil {
		return err
	}
	hashes := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 {
			hashes[fields[1]] = fields[0]
		}
	}
	for _, name := range compactAssets {
		if _, listed := hashes[name]; listed || exists(filepath.Join(runtime, name)) {
			files = append(files, compactAssets...)
			break
		}
	}
	for _, name := range files {
		file, err := os.Open(filepath.Join(runtime, filepath.FromSlash(name)))
		if err != nil {
			return err
		}
		digest := sha256.New()
		_, hashErr := io.Copy(digest, file)
		if err := errors.Join(hashErr, file.Close()); err != nil {
			return err
		}
		if fmt.Sprintf("%x", digest.Sum(nil)) != hashes[name] {
			return fmt.Errorf("程序包校验失败 %s", name)
		}
	}
	return nil
}
