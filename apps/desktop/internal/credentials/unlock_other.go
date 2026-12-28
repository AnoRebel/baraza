//go:build !linux

package credentials

// unlock has nothing to do: the system asks by itself when the keychain is used.
func unlock() (func(), error) { return func() {}, nil }
