package server

import (
	"crypto/pbkdf2"
	"crypto/sha256"
)

func pbkdf2Key(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, 600000, 32)
}
