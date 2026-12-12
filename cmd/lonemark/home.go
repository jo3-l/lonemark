package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

const homeEnvVar = "LONEMARK_HOME"

// resolveHomeFolder returns $LONEMARK_HOME, falling back to ~/.lonemark
// otherwise.
func resolveHomeFolder() (string, error) {
	if dir := os.Getenv(homeEnvVar); dir != "" {
		return dir, nil
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("%w; set %s or use -home", err, homeEnvVar)
	}
	return filepath.Join(user, ".lonemark"), nil
}

// createLockFile claims a home folder for this process, with a lock file at
// path, until unlock is called or the process ends. It fails if another
// process has the folder, or if the folder doesn't exist.
func createLockFile(path string) (unlock func(), err error) {
	home := filepath.Dir(path)
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("there is no lonemark folder at %s", home)
	}
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		err = fmt.Errorf("another lonemark is using %s; stop it first", home)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return func() { file.Close() }, nil
}
