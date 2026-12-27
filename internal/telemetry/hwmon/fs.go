// Package hwmon implements Linux hwmon telemetry for supported Corsair PSUs.
package hwmon

import (
	"os"
	"path/filepath"
)

// FS is the narrow filesystem boundary used by the collector. Implementations
// must return errors compatible with os.IsNotExist and os.IsPermission.
type FS interface {
	ReadDir(name string) ([]os.DirEntry, error)
	ReadFile(name string) ([]byte, error)
	EvalSymlinks(name string) (string, error)
}

// FileSystem is an alias for FS.
type FileSystem = FS

// OSFS reads the host operating system filesystem.
type OSFS struct{}

// OSFileSystem is an alias for OSFS.
type OSFileSystem = OSFS

// ReadDir reads a directory in filename order.
func (OSFS) ReadDir(name string) ([]os.DirEntry, error) {
	return os.ReadDir(name)
}

// ReadFile reads a complete sysfs attribute.
func (OSFS) ReadFile(name string) ([]byte, error) {
	return os.ReadFile(name)
}

// EvalSymlinks resolves a sysfs path to its underlying device path.
func (OSFS) EvalSymlinks(name string) (string, error) {
	return filepath.EvalSymlinks(name)
}
