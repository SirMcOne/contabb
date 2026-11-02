// Package secreto encrypts credentials (OSE tokens, SOL passwords,
// signing certificates) with AES-256-GCM before they reach the database.
// The key lives only in the server environment (CONTABB_CLAVE_MAESTRA).
package secreto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

// ErrSinClave means the server has no master key configured.
var ErrSinClave = errors.New("el servidor no tiene CONTABB_CLAVE_MAESTRA: no se pueden guardar credenciales")

type Caja struct{ aead cipher.AEAD }

// New takes the master key as base64 of 32 random bytes
// (openssl rand -base64 32). An empty key gives a nil Caja.
func New(claveB64 string) (*Caja, error) {
	if claveB64 == "" {
		return nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(claveB64)
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("CONTABB_CLAVE_MAESTRA debe ser base64 de 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Caja{aead: aead}, nil
}

// Cifrar seals plain; contexto (e.g. "empresa:12:nubefact_token") binds the
// ciphertext to its place, so it cannot be copied to another row.
func (c *Caja) Cifrar(plain []byte, contexto string) ([]byte, error) {
	if c == nil {
		return nil, ErrSinClave
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return c.aead.Seal(nonce, nonce, plain, []byte(contexto)), nil
}

func (c *Caja) Descifrar(sealed []byte, contexto string) ([]byte, error) {
	if c == nil {
		return nil, ErrSinClave
	}
	n := c.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("credencial cifrada inválida")
	}
	plain, err := c.aead.Open(nil, sealed[:n], sealed[n:], []byte(contexto))
	if err != nil {
		return nil, errors.New("no se pudo descifrar la credencial (¿cambió la clave maestra?)")
	}
	return plain, nil
}
