package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"golang.org/x/crypto/argon2"
)

/*
The encrypted file: one file holding every entry, sealed as a whole.

Layout: magic, a random 16-byte salt, a 12-byte nonce, then the AES-256-GCM
ciphertext of a JSON object of key to value. The key is argon2id over the
passphrase and the salt, so the passphrase is never stored and a guess costs
64 MiB and some time. The magic and salt are authenticated with the rest. Even
the server names are inside the ciphertext.
*/
const (
	fileName  = "credentials.enc"
	fileMagic = "BARAZA-CRED1\n"
	saltSize  = 16
)

type fileBackend struct {
	mu    sync.Mutex
	path  string
	salt  []byte
	key   []byte
	items map[string]string
}

func openFileBackend(directory, passphrase string) (*fileBackend, error) {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	backend := &fileBackend{path: filepath.Join(directory, fileName), items: map[string]string{}}

	sealed, err := os.ReadFile(backend.path)
	if errors.Is(err, os.ErrNotExist) {
		backend.salt = make([]byte, saltSize)
		if _, err := rand.Read(backend.salt); err != nil {
			return nil, err
		}
		backend.key = deriveKey(passphrase, backend.salt)
		return backend, nil
	}
	if err != nil {
		return nil, err
	}

	header := len(fileMagic) + saltSize
	if len(sealed) < header || string(sealed[:len(fileMagic)]) != fileMagic {
		return nil, errors.New("the credentials file is not one this application wrote")
	}
	backend.salt = sealed[len(fileMagic):header]
	backend.key = deriveKey(passphrase, backend.salt)

	aead, err := newAEAD(backend.key)
	if err != nil {
		return nil, err
	}
	if len(sealed) < header+aead.NonceSize() {
		return nil, errors.New("the credentials file is truncated")
	}
	nonce := sealed[header : header+aead.NonceSize()]
	plain, err := aead.Open(nil, nonce, sealed[header+aead.NonceSize():], sealed[:header])
	if err != nil {
		return nil, errors.New("the passphrase is wrong, or the credentials file is damaged")
	}
	if err := json.Unmarshal(plain, &backend.items); err != nil {
		return nil, fmt.Errorf("the credentials file could not be read: %w", err)
	}
	return backend, nil
}

func deriveKey(passphrase string, salt []byte) []byte {
	return argon2.IDKey([]byte(passphrase), salt, 3, 64*1024, 4, 32)
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (f *fileBackend) get(key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	value, ok := f.items[key]
	if !ok {
		return "", errNotFound
	}
	return value, nil
}

func (f *fileBackend) set(key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	previous, had := f.items[key]
	f.items[key] = value
	if err := f.flush(); err != nil {
		if had {
			f.items[key] = previous
		} else {
			delete(f.items, key)
		}
		return err
	}
	return nil
}

func (f *fileBackend) remove(key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	value, had := f.items[key]
	if !had {
		return errNotFound
	}
	delete(f.items, key)
	if err := f.flush(); err != nil {
		f.items[key] = value
		return err
	}
	return nil
}

func (f *fileBackend) keys() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Sorted(maps.Keys(f.items)), nil
}

// flush seals every entry under a fresh nonce and replaces the file atomically.
func (f *fileBackend) flush() error {
	plain, err := json.Marshal(f.items)
	if err != nil {
		return err
	}
	aead, err := newAEAD(f.key)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}

	header := append([]byte(fileMagic), f.salt...)
	sealed := append(append(header[:len(header):len(header)], nonce...), aead.Seal(nil, nonce, plain, header)...)

	temporary, err := os.CreateTemp(filepath.Dir(f.path), ".credentials-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temporary.Name()) }()

	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(sealed); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), f.path)
}
