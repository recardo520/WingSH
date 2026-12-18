// Package hostbundle encrypts and decrypts opaque WingSH migration payloads in memory.
package hostbundle

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"unicode/utf8"

	"golang.org/x/crypto/scrypt"
)

const (
	// MaxFileBytes limits the complete encrypted file, including its overhead.
	MaxFileBytes = 32 << 20
	// MaxHosts is the host limit for payload encoders and decoders. This codec
	// treats plaintext as opaque bytes and does not count hosts.
	MaxHosts = 1000

	magic            = "WINGSHB1"
	secretMagic      = "WINGSHS1"
	saltBytes        = 16
	headerBytes      = len(magic) + saltBytes
	nonceBytes       = 12
	tagBytes         = 16
	fileOverhead     = headerBytes + nonceBytes + tagBytes
	maxPasswordBytes = 1024
)

var errOpen = errors.New("hostbundle: invalid bundle or password")

// Seal encrypts plain using a fresh salt and AES-256-GCM nonce. Passwords must
// contain at least eight Unicode code points in valid UTF-8, at most 1024 bytes.
// The file is magic/version || salt || nonce || ciphertext || authentication tag;
// the entire header is authenticated. Neither input is modified. The caller
// remains responsible for clearing its plaintext and password storage.
func Seal(plain []byte, password string) ([]byte, error) {
	return seal(plain, password, magic)
}

// SealSecrets uses a distinct authenticated type so a secrets file cannot
// be mistaken for a host bundle, even with the same passphrase.
func SealSecrets(plain []byte, password string) ([]byte, error) {
	return seal(plain, password, secretMagic)
}

func seal(plain []byte, password, kind string) ([]byte, error) {
	if !validPlainSize(len(plain)) {
		return nil, errors.New("hostbundle: plaintext exceeds file size limit")
	}
	if len(password) > maxPasswordBytes || !utf8.ValidString(password) || utf8.RuneCountInString(password) < 8 {
		return nil, errors.New("hostbundle: password must contain at least 8 Unicode characters and at most 1024 bytes")
	}

	var header [headerBytes]byte
	copy(header[:], kind)
	if _, err := rand.Read(header[len(magic):]); err != nil {
		return nil, errors.New("hostbundle: unable to generate salt")
	}
	aead, err := newAEAD(password, header[len(magic):])
	if err != nil {
		return nil, errors.New("hostbundle: unable to initialize encryption")
	}
	sealed := make([]byte, headerBytes, len(plain)+fileOverhead)
	copy(sealed, header[:])
	return aead.Seal(sealed, nil, plain, header[:]), nil
}

// Open authenticates and decrypts a bundle without modifying sealed. All invalid
// inputs, including unsupported versions, return the same error and no plaintext.
// Import does not enforce the export-only minimum password length. The returned
// plaintext belongs to the caller, who is responsible for clearing it after use.
func Open(sealed []byte, password string) ([]byte, error) {
	return open(sealed, password, magic)
}

func OpenSecrets(sealed []byte, password string) ([]byte, error) {
	return open(sealed, password, secretMagic)
}

func open(sealed []byte, password, kind string) ([]byte, error) {
	// Validate all attacker-controlled lengths and the version before copying
	// the password, allocating plaintext, or running the fixed-cost KDF.
	if !validSealedSize(len(sealed)) || len(password) > maxPasswordBytes || !utf8.ValidString(password) {
		return nil, errOpen
	}
	if string(sealed[:len(magic)]) != kind {
		return nil, errOpen
	}
	aead, err := newAEAD(password, sealed[len(magic):headerBytes])
	if err != nil {
		return nil, errOpen
	}
	plain := make([]byte, len(sealed)-fileOverhead)
	opened, err := aead.Open(plain[:0], nil, sealed[headerBytes:], sealed[:headerBytes])
	if err != nil {
		// AEAD may overwrite its destination even when authentication fails.
		clear(plain)
		return nil, errOpen
	}
	return opened, nil
}

func validPlainSize(size int) bool {
	return size >= 0 && size <= MaxFileBytes-fileOverhead
}

func validSealedSize(size int) bool {
	return size >= fileOverhead && size <= MaxFileBytes
}

func newAEAD(password string, salt []byte) (cipher.AEAD, error) {
	passwordBytes := []byte(password)
	defer clear(passwordBytes)
	// These parameters are part of version 1, never read from the bundle.
	key, err := scrypt.Key(passwordBytes, salt, 32768, 8, 1, 32)
	defer clear(key)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
