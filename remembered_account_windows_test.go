package main

import (
	"os"
	"os/exec"
	"testing"
)

func TestWindowsCredentialSurvivesRestart(t *testing.T) {
	saved := rememberedCredential{Token: "fixture-token", Account: "fixture-account"}
	if path := os.Getenv("YUNXIANXIA_TEST_CREDENTIAL_PATH"); path != "" {
		got, err := newCredentialStore(path).load()
		if err != nil || got != saved {
			t.Fatal("a new process could not restore the saved test credential", err)
		}
		return
	}
	path := t.TempDir()
	store := newCredentialStore(path)
	t.Cleanup(func() {
		if err := store.remove(); err != nil {
			t.Error(err)
		}
	})
	if got, err := store.load(); err != nil || got.Token != "" {
		t.Fatal("isolated credential should start empty", err)
	}
	if err := store.save(saved); err != nil {
		t.Fatal(err)
	}
	process := exec.Command(os.Args[0], "-test.run=^TestWindowsCredentialSurvivesRestart$")
	process.Env = append(os.Environ(), "YUNXIANXIA_TEST_CREDENTIAL_PATH="+path)
	if output, err := process.CombinedOutput(); err != nil {
		t.Fatalf("second process verification failed: %v\n%s", err, output)
	}
	if err := store.remove(); err != nil {
		t.Fatal(err)
	}
	if got, err := store.load(); err != nil || got.Token != "" {
		t.Fatal("cleared credential should be absent", err)
	}
}
