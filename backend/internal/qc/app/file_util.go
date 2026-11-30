package app

import (
	"os"
	"path/filepath"
)

func readFileLimited(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxBytes {
		return nil, os.ErrInvalid
	}
	return os.ReadFile(filepath.Clean(path))
}
