package system

import "syscall"

// FileSystemOf is the file system that holds path.
func FileSystemOf(path string) (FileSystem, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return FileSystem{}, err
	}
	return fileSystem(int64(st.Type)), nil
}
