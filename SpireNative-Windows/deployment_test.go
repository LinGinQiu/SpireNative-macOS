package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func testMod(t *testing.T, dir string) {
	t.Helper()
	testFile(t, dir, "SpireAdvisor.dll", "synthetic DLL fixture")
	testFile(t, dir, "SpireAdvisor.json", `{"id":"SpireAdvisor","version":"1.8.0"}`)
}

func TestInstallAndUpdateInSecondaryLibrary(t *testing.T) {
	root := t.TempDir()
	steam := filepath.Join(root, "Steam")
	library := filepath.Join(root, "非默认 Steam 库")
	testFile(t, steam, "steamapps/libraryfolders.vdf", fmt.Sprintf("\"path\" %q\n", library))
	testFile(t, library, "steamapps/appmanifest_2868840.acf", "\"installdir\" \"Slay the Spire 2\"\n")
	wantDir := filepath.Join(library, "steamapps", "common", "Slay the Spire 2")
	testFile(t, wantDir, gameExecutable, "")
	testFile(t, wantDir, "release_info.json", `{"version":"v0.114.0"}`)
	game, err := findGame(steam, filepath.Join(root, "user"))
	if err != nil || game.dir != wantDir {
		t.Fatalf("game = %+v, err = %v", game, err)
	}

	source := filepath.Join(root, "source")
	testMod(t, source)
	if _, err := prepareAdvisor(game, source, true, false); !errors.Is(err, errGameRunning) {
		t.Fatalf("install while game running = %v", err)
	}
	if action, err := prepareAdvisor(game, source, false, false); err != nil || action != install {
		t.Fatalf("install = %v, %v", action, err)
	}
	if action, err := inspectAdvisor(game); err != nil || action != ready {
		t.Fatalf("first launch = %v, %v", action, err)
	}

	const original = `{"server_host":"192.0.2.1","server_port":6000,"auto_manage_server":true,"autoplay_enabled":true}`
	dir, path := game.modAndConfig()
	testFile(t, dir, advisorConfigName, original)
	if action, err := prepareAdvisor(game, source, false, false); err != nil || action != updateSettings {
		t.Fatalf("inspection of settings conflict = %v, %v", action, err)
	}
	before, err := os.ReadFile(path)
	if err != nil || string(before) != original {
		t.Fatalf("configuration changed before confirmation: %s, %v", before, err)
	}
	if action, err := prepareAdvisor(game, source, false, true); err != nil || action != updateSettings {
		t.Fatalf("repair = %v, %v", action, err)
	}
	backups, err := filepath.Glob(filepath.Join(dir, "SpireAdvisor.config.*.backup"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups = %v, %v", backups, err)
	}
	backedUp, err := os.ReadFile(backups[0])
	if err != nil || string(backedUp) != original {
		t.Fatalf("backup = %s, %v", backedUp, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(after, []byte(`"autoplay_enabled": true`)) {
		t.Fatalf("unrelated setting lost: %s, %v", after, err)
	}
	if action, err := inspectAdvisor(game); err != nil || action != ready {
		t.Fatalf("post-repair inspection = %v, %v", action, err)
	}
}

func TestWorkshopConfigAndDuplicate(t *testing.T) {
	root := t.TempDir()
	workshop := filepath.Join(root, "steamapps", "workshop", "content", gameID, workshopID)
	testMod(t, workshop)
	game := installation{dir: filepath.Join(root, "game"), workshop: findWorkshop([]string{root}), userData: filepath.Join(root, "user")}
	if action, err := prepareAdvisor(game, "unused", false, false); err != nil || action != createSettings {
		t.Fatalf("Workshop setup = %v, %v", action, err)
	}
	if !regular(filepath.Join(game.userData, advisorConfigName)) || exists(filepath.Join(workshop, advisorConfigName)) {
		t.Fatal("Workshop settings are not in the per-user directory")
	}
	testMod(t, game.localMod())
	if _, err := inspectAdvisor(game); !errors.Is(err, errDuplicateAdvisor) {
		t.Fatalf("duplicate Mod error = %v", err)
	}
}

func TestVerifyRuntimeCompactAssets(t *testing.T) {
	runtime := t.TempDir()
	var manifest strings.Builder
	addAsset := func(name string) {
		testFile(t, runtime, name, name)
		fmt.Fprintf(&manifest, "%x  %s\n", sha256.Sum256([]byte(name)), name)
	}
	for _, name := range []string{"game_pilot.exe", "raw_pilot.exe", "onnxruntime.dll", "onnxruntime_providers_shared.dll",
		"selftest.obs", "vocab/vocab.json", "vocab/removal-ratings.json"} {
		addAsset(name)
	}
	for role := range roleFlags {
		addAsset(strings.ToLower(role) + "-fp32.onnx")
	}
	testFile(t, runtime, "SHA256SUMS", manifest.String())
	if err := verifyRuntime(runtime); err != nil {
		t.Fatalf("legacy runtime: %v", err)
	}
	testFile(t, runtime, "ironclad-small-fp32.onnx", "unlisted graph")
	if err := verifyRuntime(runtime); err == nil {
		t.Fatal("accepted an unlisted compact graph")
	}
	for role := range roleFlags {
		name := strings.ToLower(role)
		addAsset(name + "-small-fp32.onnx")
		addAsset(name + "-fp32.weights")
	}
	testFile(t, runtime, "SHA256SUMS", manifest.String())
	if err := verifyRuntime(runtime); err != nil {
		t.Fatalf("compact runtime: %v", err)
	}
	testFile(t, runtime, "fool-fp32.weights", "changed weights")
	if err := verifyRuntime(runtime); err == nil || !strings.Contains(err.Error(), "fool-fp32.weights") {
		t.Fatalf("modified weights: %v", err)
	}
}
