package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestCopyVerifiedInstaller(t *testing.T) {
	const expected = "installer"
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(expected)))
	var dest bytes.Buffer
	if err := copyVerifiedInstaller(&dest, strings.NewReader(expected), int64(len(expected)), hash); err != nil {
		t.Fatal(err)
	}
	if dest.String() != expected {
		t.Fatalf("downloaded %q", dest.String())
	}
	for _, content := range []string{"install", "Installer", "installer with extra data"} {
		if err := copyVerifiedInstaller(&dest, strings.NewReader(content), int64(len(expected)), hash); err == nil {
			t.Fatalf("accepted invalid installer %q", content)
		}
	}
}
