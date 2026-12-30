package nativememory

import "os"

// Renaming a staged document also replaces its security metadata. Compare
// the actual files, including inherited permissions, before committing.
func checkEditSecurity(root *os.Root, name, staged string) error {
	current, err := editSecurity(root, name)
	if err != nil {
		return errEdit
	}
	next, err := editSecurity(root, staged)
	if err != nil || current != next {
		return errEdit
	}
	return nil
}

type editPermissions struct {
	mode     os.FileMode
	uid, gid uint32
	acl      string
}

func editSecurity(root *os.Root, name string) (editPermissions, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || linked(info) {
		return editPermissions{}, errEdit
	}
	f, err := root.Open(name)
	if err != nil {
		return editPermissions{}, errEdit
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !singleLink(f) {
		return editPermissions{}, errEdit
	}
	p, err := platformPermissions(f, opened)
	if err != nil {
		return editPermissions{}, errEdit
	}
	p.mode = opened.Mode()
	return p, nil
}
