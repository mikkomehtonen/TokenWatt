package hwmon

import (
	"os"
	"sync"
)

type fakeFS struct {
	mu         sync.Mutex
	dirs       map[string][]os.DirEntry
	dirErrors  map[string]error
	files      map[string][]byte
	fileErrors map[string]error
	links      map[string]string
	linkErrors map[string]error
}

func newFakeFS() *fakeFS {
	return &fakeFS{
		dirs:       make(map[string][]os.DirEntry),
		dirErrors:  make(map[string]error),
		files:      make(map[string][]byte),
		fileErrors: make(map[string]error),
		links:      make(map[string]string),
		linkErrors: make(map[string]error),
	}
}

func (f *fakeFS) ReadDir(name string) ([]os.DirEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.dirErrors[name]; err != nil {
		return nil, err
	}
	entries, ok := f.dirs[name]
	if !ok {
		return nil, notExist("readdir", name)
	}
	return append([]os.DirEntry(nil), entries...), nil
}

func (f *fakeFS) ReadFile(name string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fileErrors[name]; err != nil {
		return nil, err
	}
	data, ok := f.files[name]
	if !ok {
		return nil, notExist("open", name)
	}
	return append([]byte(nil), data...), nil
}

func (f *fakeFS) EvalSymlinks(name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.linkErrors[name]; err != nil {
		return "", err
	}
	target, ok := f.links[name]
	if !ok {
		return "", notExist("readlink", name)
	}
	return target, nil
}

func (f *fakeFS) setDir(name string, entries ...os.DirEntry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirs[name] = append([]os.DirEntry(nil), entries...)
	delete(f.dirErrors, name)
}

func (f *fakeFS) addDirEntry(name, entryName string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, entry := range f.dirs[name] {
		if entry.Name() == entryName {
			return
		}
	}
	f.dirs[name] = append(f.dirs[name], fakeEntry{name: entryName})
}

func (f *fakeFS) setDirError(name string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirErrors[name] = err
}

func (f *fakeFS) setFile(name, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[name] = []byte(value)
	delete(f.fileErrors, name)
}

func (f *fakeFS) setFileError(name string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fileErrors[name] = err
}

func (f *fakeFS) removeFile(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files, name)
	delete(f.fileErrors, name)
}

func (f *fakeFS) setLink(name, target string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.links[name] = target
	delete(f.linkErrors, name)
}

func (f *fakeFS) setLinkError(name string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.linkErrors[name] = err
}

func (f *fakeFS) removeLink(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.links, name)
}

func notExist(operation, name string) error {
	return &os.PathError{Op: operation, Path: name, Err: os.ErrNotExist}
}

type fakeEntry struct {
	name string
	dir  bool
}

func (e fakeEntry) Name() string               { return e.name }
func (e fakeEntry) IsDir() bool                { return e.dir }
func (e fakeEntry) Type() os.FileMode          { return 0 }
func (e fakeEntry) Info() (os.FileInfo, error) { return nil, os.ErrNotExist }
