package secrets

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestFileStorePermissionsAndErrors(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFileStore(filepath.Join(dir, "keyring"))
	if err != nil {
		t.Fatal(err)
	}
	psk := bytes.Repeat([]byte{0xab}, 32)
	if err := store.Put("site", psk); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "keyring", "site.key"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 600", info.Mode().Perm())
	}
	got, err := store.Get("site")
	if err != nil || !bytes.Equal(got, psk) {
		t.Fatalf("Get(site) = %x err=%v", got, err)
	}
	if err := store.Delete("site"); err != nil {
		t.Fatalf("Delete(site): %v", err)
	}
	if err := store.Delete("site"); err != nil {
		t.Fatalf("idempotent Delete(site): %v", err)
	}
	if _, err := store.Get("site"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted site error = %v, want ErrNotFound", err)
	}
	if _, err := store.Get("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "keyring", "bad.key"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get("bad"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("corrupt error = %v", err)
	}
	// Reject non-32-byte PSK
	if err := store.Put("short", []byte("too-short")); err == nil {
		t.Fatal("Put with non-32-byte PSK unexpectedly succeeded")
	}
}

func TestFileStoreStringStoreAndPathSanitization(t *testing.T) {
	dir := t.TempDir()
	keyringDir := filepath.Join(dir, "keyring")
	store, err := NewFileStore(keyringDir)
	if err != nil {
		t.Fatal(err)
	}

	// StringStore PutSecret / GetSecret / DeleteSecret
	if err := store.PutSecret("proxy:site-1", "user:p@ss=1"); err != nil {
		t.Fatalf("PutSecret: %v", err)
	}
	val, err := store.GetSecret("proxy:site-1")
	if err != nil || val != "user:p@ss=1" {
		t.Fatalf("GetSecret = %q err=%v", val, err)
	}
	if err := store.DeleteSecret("proxy:site-1"); err != nil {
		t.Fatalf("DeleteSecret: %v", err)
	}
	if _, err := store.GetSecret("proxy:site-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted secret err = %v, want ErrNotFound", err)
	}

	// Path traversal ref must stay strictly inside keyring directory
	if err := store.PutSecret("../../escaped/ref", "secret-val"); err != nil {
		t.Fatalf("PutSecret traversal ref: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "escaped", "ref.key")); !os.IsNotExist(err) {
		t.Fatalf("traversal ref escaped keyring dir")
	}
	gotEsc, err := store.GetSecret("../../escaped/ref")
	if err != nil || gotEsc != "secret-val" {
		t.Fatalf("GetSecret sanitized ref = %q err=%v", gotEsc, err)
	}
	entries, err := os.ReadDir(keyringDir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".key") {
			found = true
		}
	}
	if !found {
		t.Fatal("expected sanitized key file inside keyringDir")
	}
}

func TestKeychainStoreRejectsInvalidIdentifiers(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("KeychainStore identifier validation requires darwin")
	}
	ks := NewKeychainStore("io.noone.test.invalid")
	psk := bytes.Repeat([]byte{0x11}, 32)
	for _, badRef := range []string{"bad\"ref", "bad'ref", "bad\nref", "bad\x00ref"} {
		if err := ks.Put(badRef, psk); err == nil {
			t.Errorf("KeychainStore.Put(%q) unexpectedly succeeded", badRef)
		}
		if err := ks.PutSecret(badRef, "val"); err == nil {
			t.Errorf("KeychainStore.PutSecret(%q) unexpectedly succeeded", badRef)
		}
	}
	if err := ks.Put("valid-ref", []byte("short")); err == nil {
		t.Fatal("KeychainStore.Put with short PSK unexpectedly succeeded")
	}
}

func TestFileStoreConcurrentAccess(t *testing.T) {
	store, err := NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pskA := bytes.Repeat([]byte{0xAA}, 32)
	pskB := bytes.Repeat([]byte{0xBB}, 32)
	if err := store.Put("site", pskA); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 8*40)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		payload := pskA
		if i%2 == 1 {
			payload = pskB
		}
		go func(p []byte) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := store.Put("site", p); err != nil {
					errCh <- err
					return
				}
				got, err := store.Get("site")
				if err != nil {
					errCh <- err
					return
				}
				if !bytes.Equal(got, pskA) && !bytes.Equal(got, pskB) {
					errCh <- errors.New("corrupted PSK read during concurrent access")
					return
				}
			}
		}(payload)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent FileStore failure: %v", err)
	}
}
