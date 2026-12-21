package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
)

const (
	WorkDir   = "/tmp"
	CopiedDir = "/tmp/copied"
)

func ResolveSource(sourcePath string) (string, error) {
	if sourcePath == "" {
		return "", fmt.Errorf("source_path is required")
	}
	if !filepath.IsAbs(sourcePath) {
		return "", fmt.Errorf("source_path must be an absolute local path")
	}
	resolved, err := filepath.EvalSymlinks(sourcePath)
	if err != nil {
		return "", fmt.Errorf("resolve source_path: %w", err)
	}
	return resolved, nil
}

func HashFile(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func CopyPath(hash string) string {
	return path.Join(CopiedDir, hash[:2], hash)
}
