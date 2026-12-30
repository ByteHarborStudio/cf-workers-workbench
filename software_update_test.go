package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSoftwareReleaseSelectsVerifiedPackageForCurrentPlatform(t *testing.T) {
	const metadata = `{"tag_name":"v1.0.10","assets":[
		{"name":"Yunxianxia-1.0.10-win-x64.zip","digest":"sha256:invalid","size":100},
		{"name":"Yunxianxia-1.0.10-linux-arm64.tar.gz","digest":"sha256:%s","size":120},
		{"name":"Yunxianxia-1.0.10-macos-x64.zip","digest":"sha256:%s","size":140}
	]}`
	digest := strings.Repeat("ab", 32)
	var github githubRelease
	if err := json.Unmarshal([]byte(fmt.Sprintf(metadata, digest, digest)), &github); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		current, system, arch, packageName string
		available                          bool
	}{
		{"1.0.9", "linux", "arm64", "Yunxianxia-1.0.10-linux-arm64.tar.gz", true},
		{"1.0.2", "darwin", "amd64", "Yunxianxia-1.0.10-macos-x64.zip", true},
		{"1.0.2", "windows", "amd64", "", true},
		{"1.0.2", "windows", "arm64", "", true},
		{"1.0.10", "linux", "arm64", "", false},
		{"1.1.0", "linux", "arm64", "", false},
	} {
		got := softwareReleaseFor(github, test.current, test.system, test.arch)
		if got.Available != test.available || got.AssetName != test.packageName {
			t.Errorf("%+v: got version %s, package %q (available %t)", test, got.Version, got.AssetName, got.Available)
		}
	}
}

func TestInvalidUpdateDownloadPreservesExistingFile(t *testing.T) {
	directory := t.TempDir()
	destination := filepath.Join(directory, "update.zip")
	if err := os.WriteFile(destination, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	content := "package data"
	release := SoftwareRelease{digest: fmt.Sprintf("%x", sha256.Sum256([]byte(content))), size: int64(len(content))}
	for _, invalid := range []string{"wrong digest", content + "x", content[:len(content)-1]} {
		if err := saveVerifiedRelease(strings.NewReader(invalid), release, destination); err == nil {
			t.Fatal("accepted invalid package")
		}
		contents, err := os.ReadFile(destination)
		if err != nil || string(contents) != "existing" {
			t.Fatalf("existing file changed: %q, %v", contents, err)
		}
	}
	if err := saveVerifiedRelease(strings.NewReader(content), release, destination); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(destination)
	if err != nil || string(contents) != content {
		t.Fatalf("package missing: %q, %v", contents, err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected temporary files: %v, %v", entries, err)
	}
}
