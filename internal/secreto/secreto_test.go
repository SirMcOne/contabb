package secreto

import (
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func TestCaja(t *testing.T) {
	k := make([]byte, 32)
	rand.Read(k)
	c, err := New(base64.StdEncoding.EncodeToString(k))
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.Cifrar([]byte("token-secreto"), "empresa:1:token")
	if err != nil {
		t.Fatal(err)
	}
	if p, err := c.Descifrar(s, "empresa:1:token"); err != nil || string(p) != "token-secreto" {
		t.Fatalf("%q %v", p, err)
	}
	if _, err := c.Descifrar(s, "empresa:2:token"); err == nil {
		t.Error("ciphertext accepted in another context")
	}
	var sin *Caja
	if _, err := sin.Cifrar([]byte("x"), ""); err != ErrSinClave {
		t.Error("nil Caja must refuse")
	}
	if _, err := New("corta"); err == nil {
		t.Error("short key accepted")
	}
}
