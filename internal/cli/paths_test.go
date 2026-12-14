package cli

import "testing"

func TestShownPathIsRelativeInsideTheFolder(t *testing.T) {
	const cwd = "/home/dev/work"
	cases := []struct{ path, dir, name string }{
		{"/home/dev/work/0000000000001.pdf", "./", "0000000000001.pdf"},
		{"/home/dev/work/out/0000000000001.pdf", "./out/", "0000000000001.pdf"},
		{"/tmp/out/0000000000001.pdf", "/tmp/out/", "0000000000001.pdf"},
		{"/home/dev/0000000000001.pdf", "/home/dev/", "0000000000001.pdf"},
	}
	for _, tc := range cases {
		if dir, name := splitPath(tc.path, cwd); dir != tc.dir || name != tc.name {
			t.Errorf("%s: %q %q", tc.path, dir, name)
		}
	}
}
