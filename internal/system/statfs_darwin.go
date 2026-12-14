package system

import "syscall"

// memoryFileSystems keep their files in memory on macOS.
var memoryFileSystems = map[string]bool{"tmpfs": true, "devfs": true}

// FileSystemOf is the file system that holds path, by the type name that
// statfs(2) gives on macOS.
func FileSystemOf(path string) (FileSystem, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return FileSystem{}, err
	}
	name := make([]byte, 0, len(st.Fstypename))
	for _, c := range st.Fstypename {
		if c == 0 {
			break
		}
		name = append(name, byte(c))
	}
	return FileSystem{Name: string(name), Memory: memoryFileSystems[string(name)]}, nil
}
