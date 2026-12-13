package secrets

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

var ErrNotFound = errors.New("credential not found")

// Store persists 32-byte site PSKs outside SQLite and logs.
type Store interface {
	Put(ref string, psk []byte) error
	Get(ref string) ([]byte, error)
	Delete(ref string) error
}

// StringStore optionally persists arbitrary short UTF-8 secrets (such as proxy credentials)
// outside SQLite and logs. Both KeychainStore and FileStore implement this interface.
type StringStore interface {
	PutSecret(ref string, value string) error
	GetSecret(ref string) (string, error)
	DeleteSecret(ref string) error
}

// GeneratePSK creates a cryptographically random 32-byte pre-shared key.
func GeneratePSK() ([]byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// KeychainStore stores secrets in the macOS login Keychain via `/usr/bin/security` (zero CGO).
type KeychainStore struct {
	service string
}

func NewKeychainStore(service string) *KeychainStore {
	if service == "" {
		service = "io.noone.desktop.psk"
	}
	return &KeychainStore{service: service}
}

func (k *KeychainStore) Put(ref string, psk []byte) error {
	if runtime.GOOS != "darwin" {
		return errors.New("keychain store requires macOS")
	}
	if len(psk) != 32 {
		return errors.New("psk must be 32 bytes")
	}
	if strings.ContainsAny(ref, "\"'\r\n\x00") || strings.ContainsAny(k.service, "\"'\r\n\x00") {
		return errors.New("invalid keychain identifier")
	}
	hexVal := hex.EncodeToString(psk)
	// Pass the secret through `/usr/bin/security -i` stdin so the PSK never appears in process argv.
	cmd := exec.Command("/usr/bin/security", "-i")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s %q -a %q -w %q\n", k.service, ref, hexVal))
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("keychain put failed: %w", err)
	}
	return nil
}

func (k *KeychainStore) Get(ref string) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("keychain store requires macOS")
	}
	cmd := exec.Command("/usr/bin/security", "find-generic-password", "-s", k.service, "-a", ref, "-w")
	out, err := cmd.Output()
	if err != nil {
		return nil, ErrNotFound
	}
	raw, err := hex.DecodeString(strings.TrimSpace(string(out)))
	if err != nil || len(raw) != 32 {
		return nil, ErrNotFound
	}
	return raw, nil
}

func (k *KeychainStore) Delete(ref string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	cmd := exec.Command("/usr/bin/security", "delete-generic-password", "-s", k.service, "-a", ref)
	_ = cmd.Run()
	return nil
}

func (k *KeychainStore) PutSecret(ref string, value string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("keychain store requires macOS")
	}
	if strings.ContainsAny(ref, "\"'\r\n\x00") || strings.ContainsAny(k.service, "\"'\r\n\x00") {
		return errors.New("invalid keychain identifier")
	}
	hexVal := hex.EncodeToString([]byte(value))
	cmd := exec.Command("/usr/bin/security", "-i")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s %q -a %q -w %q\n", k.service, ref, hexVal))
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("keychain put secret failed: %w", err)
	}
	return nil
}

func (k *KeychainStore) GetSecret(ref string) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", errors.New("keychain store requires macOS")
	}
	cmd := exec.Command("/usr/bin/security", "find-generic-password", "-s", k.service, "-a", ref, "-w")
	out, err := cmd.Output()
	if err != nil {
		return "", ErrNotFound
	}
	raw, err := hex.DecodeString(strings.TrimSpace(string(out)))
	if err != nil {
		return "", ErrNotFound
	}
	return string(raw), nil
}

func (k *KeychainStore) DeleteSecret(ref string) error {
	return k.Delete(ref)
}

// FileStore stores credentials in a mode-0600 file inside a dedicated workspace keyring directory (for isolated tests/headless CI).
type FileStore struct {
	mu  sync.RWMutex
	dir string
}

func NewFileStore(dir string) (*FileStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &FileStore{dir: dir}, nil
}

var fileStoreUnsafeChars = strings.NewReplacer(
	"/", "_",
	"\\", "_",
	"..", "_",
	":", "_",
	"<", "_",
	">", "_",
	"\"", "_",
	"|", "_",
	"?", "_",
	"*", "_",
)

// PathFor returns the sanitized key file path for ref inside the keyring directory.
func (f *FileStore) PathFor(ref string) string {
	return filepath.Join(f.dir, fileStoreUnsafeChars.Replace(ref)+".key")
}

func (f *FileStore) legacyPathFor(ref string) string {
	safe := strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(ref)
	return filepath.Join(f.dir, safe+".key")
}

func (f *FileStore) readKeyFile(ref string) ([]byte, error) {
	cur := f.PathFor(ref)
	b, err := os.ReadFile(cur)
	if err == nil || !os.IsNotExist(err) {
		return b, err
	}
	if runtime.GOOS != "windows" {
		if legacy := f.legacyPathFor(ref); legacy != cur {
			return os.ReadFile(legacy)
		}
	}
	return nil, err
}

func (f *FileStore) removeLegacyKeyFile(ref string) {
	if runtime.GOOS == "windows" {
		return
	}
	cur := f.PathFor(ref)
	if legacy := f.legacyPathFor(ref); legacy != cur {
		_ = os.Remove(legacy)
	}
}

func writeSecretFileAtomic(dest string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".secret-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func (f *FileStore) Put(ref string, psk []byte) error {
	if len(psk) != 32 {
		return errors.New("psk must be 32 bytes")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := writeSecretFileAtomic(f.PathFor(ref), []byte(hex.EncodeToString(psk))); err != nil {
		return err
	}
	f.removeLegacyKeyFile(ref)
	return nil
}

func (f *FileStore) Get(ref string) ([]byte, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	b, err := f.readKeyFile(ref)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(raw) != 32 {
		return nil, ErrNotFound
	}
	return raw, nil
}

func (f *FileStore) Delete(ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	err := os.Remove(f.PathFor(ref))
	f.removeLegacyKeyFile(ref)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (f *FileStore) PutSecret(ref string, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := writeSecretFileAtomic(f.PathFor(ref), []byte(hex.EncodeToString([]byte(value)))); err != nil {
		return err
	}
	f.removeLegacyKeyFile(ref)
	return nil
}

func (f *FileStore) GetSecret(ref string) (string, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	b, err := f.readKeyFile(ref)
	if err != nil {
		if os.IsNotExist(err) {
			return "", ErrNotFound
		}
		return "", err
	}
	raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil {
		return "", ErrNotFound
	}
	return string(raw), nil
}

func (f *FileStore) DeleteSecret(ref string) error {
	return f.Delete(ref)
}
