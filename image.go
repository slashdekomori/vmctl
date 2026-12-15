package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Image is a resolved image on the (NFS-mounted) repository.
type Image struct {
	Name    string
	Version string // the real directory name, even if "latest" was requested
	Path    string // absolute path to the .qcow2 file
}

// resolveImage maps "name" (= latest) or "name@version" to a qcow2 file under root.
// Layout: <root>/<name>/<version>/<anything>.qcow2, with <root>/<name>/latest a symlink.
// The repository is trusted: no checksum is verified here.
func resolveImage(root, ref string) (*Image, error) {
	name, ver := splitImageRef(ref)
	if ver == "" {
		ver = "latest"
	}
	dir := filepath.Join(root, name, ver)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("image %q: %w", ref, err)
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(resolved)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("image %q: %s is not a directory", ref, resolved)
	}
	entries, err := os.ReadDir(resolved)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".qcow2") {
			files = append(files, e.Name())
		}
	}
	if len(files) != 1 {
		return nil, fmt.Errorf("image %q: expected exactly one .qcow2 in %s, found %d", ref, resolved, len(files))
	}
	p := filepath.Join(resolved, files[0])
	if strings.Contains(p, ",") {
		return nil, fmt.Errorf("image path %q contains a comma, which qm cannot take in import-from", p)
	}
	return &Image{Name: name, Version: filepath.Base(resolved), Path: p}, nil
}
