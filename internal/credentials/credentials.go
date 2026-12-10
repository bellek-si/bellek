// Package credentials keeps the keys bellek login stores, one for each server.
package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const (
	dirName    = "bellek"
	fileName   = "credentials.json"
	dirMode    = 0o700
	fileMode   = 0o600
	othersMode = 0o077
)

type Credential struct {
	Token     string    `json:"token"`
	KeyName   string    `json:"keyName,omitempty"`
	User      string    `json:"user,omitempty"`
	Workspace string    `json:"workspace,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitzero"`
}

type file struct {
	Servers map[string]Credential `json:"servers"`
}

func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, dirName, fileName), nil
}

func read() (file, string, error) {
	f := file{Servers: map[string]Credential{}}
	path, err := Path()
	if err != nil {
		return f, "", err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, path, nil
	}
	if err != nil {
		return f, path, err
	}
	// A key someone else could have put there would send every capture to
	// their workspace.
	if !info.Mode().IsRegular() {
		return f, path, errors.New(path + " is not a regular file; remove it and run bellek login")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&othersMode != 0 {
		return f, path, fmt.Errorf("%s is open to other users; run chmod 600 %s, or remove it and run bellek login", path, path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return f, path, err
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return f, path, errors.New(path + " is not valid JSON; remove it and run bellek login")
	}
	if f.Servers == nil {
		f.Servers = map[string]Credential{}
	}
	return f, path, nil
}

// Load reports false when no login is stored for the server.
func Load(server string) (Credential, bool, error) {
	f, _, err := read()
	if err != nil {
		return Credential{}, false, err
	}
	c, ok := f.Servers[server]
	return c, ok && c.Token != "", nil
}

func Save(server string, c Credential) error {
	f, path, err := read()
	if err != nil {
		return err
	}
	f.Servers[server] = c
	return write(path, f)
}

func Delete(server string) error {
	f, path, err := read()
	if err != nil {
		return err
	}
	if _, ok := f.Servers[server]; !ok {
		return nil
	}
	delete(f.Servers, server)
	return write(path, f)
}

// write replaces the file through a rename, so a hook that reads it while a
// login runs sees the old file or the new one, never half of one.
func write(path string, f file) error {
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, fileName+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(fileMode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
