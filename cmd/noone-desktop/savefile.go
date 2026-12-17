package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func writeStreamAtomically(destPath string, writeFn func(w io.Writer) error) error {
	dir := filepath.Dir(destPath)
	tmp, err := os.CreateTemp(dir, ".noone-save-*")
	if err != nil {
		return fmt.Errorf("create temp save file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := writeFn(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return fmt.Errorf("replace destination file: %w", err)
	}
	cleanup = false
	return nil
}

func writeFileAtomically(destPath string, data []byte) error {
	return writeStreamAtomically(destPath, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

func copyFileAtomically(srcPath, destPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	return writeStreamAtomically(destPath, func(w io.Writer) error {
		_, err := io.Copy(w, src)
		return err
	})
}
