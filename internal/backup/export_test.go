package backup

// Exists reports whether the named path is present, without following a final
// symlink. It is here for the tests of both packages in this directory.
func (r *Root) Exists(name string) (bool, error) {
	_, err := r.Lstat(name)
	if isNotExist(err) {
		return false, nil
	}
	return err == nil, err
}
