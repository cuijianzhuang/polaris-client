//go:build windows

package daemon

// Windows: the token file relies on the ProgramData ACL, the
// same boundary as the state files it replaces.
func chownToDirOwner(path, dir string) {}
