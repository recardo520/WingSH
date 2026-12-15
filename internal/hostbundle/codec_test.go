package hostbundle

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"strings"
	"testing"

	"golang.org/x/crypto/scrypt"
)

func TestRoundTrip(t *testing.T) {
	for _, tt := range []struct {
		name  string
		plain []byte
	}{
		{"nil", nil},
		{"empty", []byte{}},
		{"binary", []byte{0, 255, 128, 1, 0, 13, 10}},
		{"hosts", []byte(`{"hosts":[{"name":"服务器","password":"secret"}]}`)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := bytes.Clone(tt.plain)
			sealed, err := Seal(tt.plain, "迁移密码八个字符")
			if err != nil {
				t.Fatal(err)
			}
			if len(sealed) != len(tt.plain)+52 || string(sealed[:8]) != "WINGSHB1" {
				t.Fatal("unexpected file format")
			}
			sealedCopy := bytes.Clone(sealed)
			opened, err := Open(sealed, "迁移密码八个字符")
			if err != nil || !bytes.Equal(opened, original) {
				t.Fatal("round trip failed", err)
			}
			defer clear(opened)
			if !bytes.Equal(tt.plain, original) || !bytes.Equal(sealed, sealedCopy) {
				t.Fatal("input was modified")
			}
			if len(opened) != 0 {
				opened[0] ^= 1
				if !bytes.Equal(tt.plain, original) || !bytes.Equal(sealed, sealedCopy) {
					t.Fatal("returned plaintext aliases an input")
				}
			}
		})
	}
}

func TestRandomSaltAndNonce(t *testing.T) {
	first, err := Seal([]byte("same payload"), "password")
	if err != nil {
		t.Fatal(err)
	}
	second, err := Seal([]byte("same payload"), "password")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, second) || bytes.Equal(first[8:24], second[8:24]) || bytes.Equal(first[24:36], second[24:36]) {
		t.Fatal("salt, nonce, or encrypted file was reused")
	}
}

func TestOpenRejectsInvalidDataUniformly(t *testing.T) {
	sealed, err := Seal([]byte("sensitive host migration data"), "correct password")
	if err != nil {
		t.Fatal(err)
	}
	assertRejected := func(t *testing.T, data []byte, password string) {
		t.Helper()
		original := bytes.Clone(data)
		plain, err := Open(data, password)
		if err != errOpen || plain != nil {
			t.Fatal("expected uniform error and no plaintext")
		}
		if !bytes.Equal(data, original) {
			t.Fatal("failed open modified input")
		}
	}
	for _, password := range []string{"wrong password", "short", "", strings.Repeat("x", 1025), "invalid\xffpassword"} {
		t.Run("password", func(t *testing.T) { assertRejected(t, sealed, password) })
	}
	for _, tt := range []struct {
		name   string
		offset int
	}{
		{"magic", 0},
		{"version", 7},
		{"salt", 8},
		{"salt end", 23},
		{"nonce", 24},
		{"nonce end", 35},
		{"ciphertext", 36},
		{"tag", len(sealed) - 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			modified := bytes.Clone(sealed)
			modified[tt.offset] ^= 1
			assertRejected(t, modified, "correct password")
		})
	}
	for _, size := range []int{0, 7, 8, 23, 24, 35, 36, 51, 52, len(sealed) - 1} {
		t.Run("truncated", func(t *testing.T) { assertRejected(t, sealed[:size], "correct password") })
	}
	t.Run("appended", func(t *testing.T) {
		assertRejected(t, append(bytes.Clone(sealed), 0), "correct password")
	})
}

func TestPasswordBounds(t *testing.T) {
	for _, password := range []string{"", "1234567", "中文密码七字符", strings.Repeat("x", 1025), strings.Repeat("界", 342), "12345678\xff"} {
		sealed, err := Seal(nil, password)
		if err == nil || sealed != nil {
			t.Fatal("accepted invalid export password")
		}
	}
	for _, password := range []string{"12345678", "中文密码八个字符", strings.Repeat("x", 1024), strings.Repeat("界", 341) + "x"} {
		sealed, err := Seal(nil, password)
		if err != nil {
			t.Fatal("rejected valid export password", err)
		}
		plain, err := Open(sealed, password)
		if err != nil || len(plain) != 0 {
			t.Fatal("valid boundary password did not round trip", err)
		}
		clear(plain)
	}
}

func TestSizeGuards(t *testing.T) {
	if MaxFileBytes != 32*1024*1024 || MaxHosts != 1000 || fileOverhead != 52 {
		t.Fatal("unexpected format limits")
	}
	// Exercise the same predicates used before allocations and scrypt without
	// allocating or encrypting multi-megabyte test payloads.
	for _, tt := range []struct {
		size        int
		plain, file bool
	}{
		{-1, false, false},
		{0, true, false},
		{fileOverhead - 1, true, false},
		{fileOverhead, true, true},
		{MaxFileBytes - fileOverhead, true, true},
		{MaxFileBytes - fileOverhead + 1, false, true},
		{MaxFileBytes, false, true},
		{MaxFileBytes + 1, false, false},
		{int(^uint(0) >> 1), false, false},
	} {
		if validPlainSize(tt.size) != tt.plain || validSealedSize(tt.size) != tt.file {
			t.Errorf("incorrect size guard at %d", tt.size)
		}
	}
}

func TestVersionOneWireFormat(t *testing.T) {
	const password = "wire format password"
	plain := []byte("opaque payload")
	sealed, err := Seal(plain, password)
	if err != nil {
		t.Fatal(err)
	}
	// Independently derive the key to lock down the v1 KDF, salt placement,
	// AES key length, nonce framing, and authenticated magic/version + salt.
	key, err := scrypt.Key([]byte(password), sealed[8:24], 32768, 8, 1, 32)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := aead.Open(nil, nil, sealed[24:], sealed[:24])
	if err != nil || !bytes.Equal(opened, plain) {
		t.Fatal("v1 wire format mismatch", err)
	}
	clear(opened)
	for _, aad := range [][]byte{nil, sealed[:8], sealed[8:24]} {
		opened, err := aead.Open(nil, nil, sealed[24:], aad)
		clear(opened)
		if err == nil {
			t.Fatal("accepted incomplete authenticated header")
		}
	}
	// Import accepts a legacy short password even though Seal rejects it.
	legacyAEAD, err := newAEAD("short", sealed[8:24])
	if err != nil {
		t.Fatal(err)
	}
	legacy := legacyAEAD.Seal(bytes.Clone(sealed[:24]), nil, plain, sealed[:24])
	opened, err = Open(legacy, "short")
	if err != nil || !bytes.Equal(opened, plain) {
		t.Fatal("import applied the export-only minimum password length", err)
	}
	clear(opened)
}
