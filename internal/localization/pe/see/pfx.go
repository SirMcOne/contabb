package see

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/asn1"
	"errors"
	"hash"
	"unicode/utf16"
)

// PKCS#12 files in BER (indefinite lengths) must be rewritten as DER
// before the reader accepts them. The file's MAC covers the BER bytes of
// the authenticated safe, so pfxADER checks it with the password and
// computes it again over the DER version.

type pfxDER struct {
	Version  int
	AuthSafe pfxContentInfo
	MacData  pfxMacData `asn1:"optional"`
}

type pfxContentInfo struct {
	ContentType asn1.ObjectIdentifier
	Content     asn1.RawValue `asn1:"tag:0,explicit,optional"`
}

type pfxMacData struct {
	Mac struct {
		Algorithm struct {
			Algorithm  asn1.ObjectIdentifier
			Parameters asn1.RawValue `asn1:"optional"`
		}
		Digest []byte
	}
	MacSalt    []byte
	Iterations int `asn1:"optional,default:1"`
}

var (
	oidSHA1   = asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}
	oidSHA256 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
)

// ErrClavePFX means the MAC does not match: the password is wrong.
var ErrClavePFX = errors.New("la clave del certificado no es correcta")

func pfxADER(data []byte, clave string) ([]byte, error) {
	plano, err := aDER(data) // outer structure only: the safe's bytes stay as signed
	if err != nil {
		return nil, err
	}
	var p pfxDER
	if _, err := asn1.Unmarshal(plano, &p); err != nil {
		return nil, err
	}
	// [0] EXPLICIT holds an OCTET STRING; the MAC covers its content
	var octetos asn1.RawValue
	if _, err := asn1.Unmarshal(p.AuthSafe.Content.Bytes, &octetos); err != nil {
		return nil, err
	}
	original := octetos.Bytes
	profundo, err := aDERProfundo(original)
	if err != nil {
		return nil, err
	}
	if len(p.MacData.Mac.Algorithm.Algorithm) == 0 {
		return nil, errors.New("el certificado no tiene código de integridad (MAC)")
	}
	nuevo := func() hash.Hash { return sha1.New() }
	tam := 20
	switch {
	case p.MacData.Mac.Algorithm.Algorithm.Equal(oidSHA1):
	case p.MacData.Mac.Algorithm.Algorithm.Equal(oidSHA256):
		nuevo, tam = sha256.New, 32
	default:
		return nil, errors.New("algoritmo de integridad del certificado no admitido")
	}
	pw := bmp(clave)
	key := kdf(nuevo, tam, pw, p.MacData.MacSalt, p.MacData.Iterations)
	m := hmac.New(nuevo, key)
	m.Write(original)
	if !hmac.Equal(m.Sum(nil), p.MacData.Mac.Digest) {
		return nil, ErrClavePFX
	}
	m = hmac.New(nuevo, key)
	m.Write(profundo)
	p.MacData.Mac.Digest = m.Sum(nil)
	envuelto, err := asn1.Marshal(profundo) // OCTET STRING
	if err != nil {
		return nil, err
	}
	p.AuthSafe.Content = asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: envuelto}
	return asn1.Marshal(p)
}

// aDERProfundo converts like aDER and also descends into OCTET STRINGs
// that hold ASN.1 (the safe contents), leaving encrypted bytes as they are.
func aDERProfundo(ber []byte) ([]byte, error) {
	d, err := aDER(ber)
	if err != nil {
		return nil, err
	}
	return descender(d), nil
}

func descender(d []byte) []byte {
	var out bytes.Buffer
	for len(d) > 0 {
		el, n, err := leerElemento(d)
		if err != nil {
			out.Write(d)
			break
		}
		out.Write(transformar(el))
		d = d[n:]
	}
	return out.Bytes()
}

func transformar(el []byte) []byte {
	tag, contenido := partes(el)
	switch {
	case tag == 0x04 && len(contenido) > 1 && contenido[0] == 0x30:
		// an OCTET STRING whose content parses fully as ASN.1 is converted too
		if conv, err := aDER(contenido); err == nil {
			if _, n, err := leerElemento(contenido); err == nil && n == len(contenido) {
				return der([]byte{0x04}, descender(conv))
			}
		}
		return el
	case tag&0x20 != 0: // constructed
		return der([]byte{tag}, descender(contenido))
	}
	return el
}

// bmp encodes a password as PKCS#12 expects: UTF-16BE with a final NUL.
func bmp(s string) []byte {
	var out []byte
	for _, r := range utf16.Encode([]rune(s)) {
		out = append(out, byte(r>>8), byte(r))
	}
	return append(out, 0, 0)
}

// kdf is the PKCS#12 key derivation (RFC 7292, appendix B.2) for the MAC
// key (ID 3).
func kdf(nuevo func() hash.Hash, n int, pw, salt []byte, iter int) []byte {
	if iter < 1 {
		iter = 1
	}
	v := 64
	D := bytes.Repeat([]byte{3}, v)
	rellenar := func(b []byte) []byte {
		if len(b) == 0 {
			return nil
		}
		l := v * ((len(b) + v - 1) / v)
		out := make([]byte, l)
		for i := range out {
			out[i] = b[i%len(b)]
		}
		return out
	}
	I := append(rellenar(salt), rellenar(pw)...)
	var A []byte
	for len(A) < n {
		h := nuevo()
		h.Write(D)
		h.Write(I)
		Ai := h.Sum(nil)
		for j := 1; j < iter; j++ {
			h = nuevo()
			h.Write(Ai)
			Ai = h.Sum(nil)
		}
		A = append(A, Ai...)
		B := rellenar(Ai)[:v]
		for k := 0; k+v <= len(I); k += v {
			carry := 1
			for x := v - 1; x >= 0; x-- {
				s := int(I[k+x]) + int(B[x]) + carry
				I[k+x] = byte(s)
				carry = s >> 8
			}
		}
	}
	return A[:n]
}
