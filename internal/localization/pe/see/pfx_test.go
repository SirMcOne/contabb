package see

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/asn1"
	"errors"
	"testing"

	"software.sslmate.com/src/go-pkcs12"
)

// aBER re-encodes DER with indefinite lengths everywhere, descending into
// OCTET STRINGs that hold ASN.1, as Windows and keytool exports do.
func aBER(t *testing.T, d []byte) []byte {
	var out bytes.Buffer
	for len(d) > 0 {
		el, n, err := leerElemento(d)
		if err != nil {
			t.Fatal(err)
		}
		tag, contenido := partes(el)
		switch {
		case tag&0x20 != 0:
			out.Write([]byte{tag, 0x80})
			out.Write(aBER(t, contenido))
			out.Write([]byte{0, 0})
		case tag == 0x04 && len(contenido) > 1 && contenido[0] == 0x30:
			if _, m, err := leerElemento(contenido); err == nil && m == len(contenido) {
				// constructed OCTET STRING in two chunks holding BER
				inner := aBER(t, contenido)
				mitad := len(inner) / 2
				out.Write([]byte{0x24, 0x80})
				out.Write(der([]byte{0x04}, inner[:mitad]))
				out.Write(der([]byte{0x04}, inner[mitad:]))
				out.Write([]byte{0, 0})
				break
			}
			out.Write(el)
		case tag == 0x80 && len(contenido) > 16:
			// encrypted content, [0] IMPLICIT: constructed, in chunks
			mitad := len(contenido) / 2
			out.Write([]byte{0xa0, 0x80})
			out.Write(der([]byte{0x04}, contenido[:mitad]))
			out.Write(der([]byte{0x04}, contenido[mitad:]))
			out.Write([]byte{0, 0})
		default:
			out.Write(el)
		}
		d = d[n:]
	}
	return out.Bytes()
}

func TestPFXenBER(t *testing.T) {
	c := certificado(t)
	derPFX, err := pkcs12.Modern.Encode(c.key, c.cert, nil, "clave ñ")
	if err != nil {
		t.Fatal(err)
	}
	// build the BER file: BER safe, MAC over its BER bytes, BER outer layers
	var p pfxDER
	if _, err := asn1.Unmarshal(derPFX, &p); err != nil {
		t.Fatal(err)
	}
	var oct asn1.RawValue
	asn1.Unmarshal(p.AuthSafe.Content.Bytes, &oct)
	safeBER := aBER(t, oct.Bytes)
	key := kdf(sha256.New, 32, bmp("clave ñ"), p.MacData.MacSalt, p.MacData.Iterations)
	m := hmac.New(sha256.New, key)
	m.Write(oct.Bytes)
	if !hmac.Equal(m.Sum(nil), p.MacData.Mac.Digest) {
		t.Fatal("kdf/hmac does not reproduce the library's MAC")
	}
	m = hmac.New(sha256.New, key)
	m.Write(safeBER)
	p.MacData.Mac.Digest = m.Sum(nil)
	octBER, _ := asn1.Marshal(safeBER)
	p.AuthSafe.Content = asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: octBER}
	conMac, _ := asn1.Marshal(p)
	ber := aBER(t, conMac)
	if _, _, _, err := pkcs12.DecodeChain(ber, "clave ñ"); err == nil {
		t.Fatal("the test file is not BER enough to reproduce the problem")
	}

	got, err := LeerPFX(ber, "clave ñ")
	if err != nil {
		t.Fatalf("BER certificate rejected: %v", err)
	}
	if got.Titular() != "PRUEBA CONTABB" {
		t.Errorf("titular %q", got.Titular())
	}
	if _, err := LeerPFX(ber, "otra"); !errors.Is(err, ErrClavePFX) {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := LeerPFX(derPFX, "clave ñ"); err != nil {
		t.Errorf("DER certificate: %v", err)
	}
}
