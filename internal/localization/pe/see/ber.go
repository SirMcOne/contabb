package see

import (
	"bytes"
	"errors"
)

// aDER rewrites a BER encoding as DER: indefinite lengths become definite
// and constructed OCTET STRINGs are joined into one primitive string.
// Certificates exported from Windows or Java keytool often come in BER,
// which the PKCS#12 reader rejects ("indefinite length found (not DER)").
func aDER(ber []byte) ([]byte, error) {
	var out bytes.Buffer
	rest := ber
	for len(rest) > 0 {
		if len(rest) >= 2 && rest[0] == 0 && rest[1] == 0 {
			break // trailing end-of-contents of a malformed file
		}
		el, n, err := leerElemento(rest)
		if err != nil {
			return nil, err
		}
		out.Write(el)
		rest = rest[n:]
	}
	return out.Bytes(), nil
}

// leerElemento converts the element at the start of b and returns it in
// DER together with the number of BER bytes consumed.
func leerElemento(b []byte) ([]byte, int, error) {
	if len(b) < 2 {
		return nil, 0, errors.New("ASN.1 truncado")
	}
	// identifier octets (high tag numbers span several bytes)
	i := 1
	if b[0]&0x1f == 0x1f {
		for i < len(b) && b[i]&0x80 != 0 {
			i++
		}
		i++
	}
	if i >= len(b) {
		return nil, 0, errors.New("ASN.1 truncado")
	}
	tag := b[:i]
	constructed := b[0]&0x20 != 0
	// length octets
	l := int(b[i])
	i++
	indefinida := false
	switch {
	case l == 0x80:
		indefinida = true
	case l > 0x80:
		n := l & 0x7f
		if n > 4 || i+n > len(b) {
			return nil, 0, errors.New("longitud ASN.1 inválida")
		}
		l = 0
		for _, c := range b[i : i+n] {
			l = l<<8 | int(c)
		}
		i += n
	}
	if !constructed {
		if indefinida || i+l > len(b) {
			return nil, 0, errors.New("ASN.1 inválido")
		}
		return der(tag, b[i:i+l]), i + l, nil
	}
	// constructed: convert every child
	var hijos [][]byte
	var octetos bytes.Buffer // pieces of a constructed OCTET STRING
	octetString := len(tag) == 1 && tag[0] == 0x24
	pos := i
	for {
		if indefinida {
			if pos+2 > len(b) {
				return nil, 0, errors.New("ASN.1 sin fin de contenido")
			}
			if b[pos] == 0 && b[pos+1] == 0 {
				pos += 2
				break
			}
		} else if pos >= i+l {
			break
		}
		h, n, err := leerElemento(b[pos:])
		if err != nil {
			return nil, 0, err
		}
		if octetString {
			// the child is a primitive OCTET STRING in DER: keep its content
			_, contenido := partes(h)
			octetos.Write(contenido)
		} else {
			hijos = append(hijos, h)
		}
		pos += n
	}
	if !indefinida && pos != i+l {
		return nil, 0, errors.New("longitud ASN.1 inconsistente")
	}
	if octetString {
		return der([]byte{0x04}, octetos.Bytes()), pos, nil
	}
	// PKCS#7 EncryptedContentInfo: SEQUENCE { OID, AlgorithmIdentifier,
	// [0] IMPLICIT OCTET STRING }. In BER the [0] often comes constructed,
	// in chunks; DER needs it primitive (0x80) with the chunks joined.
	if len(tag) == 1 && tag[0] == 0x30 && len(hijos) == 3 && hijos[0][0] == 0x06 && hijos[1][0] == 0x30 && hijos[2][0] == 0xa0 {
		if junto, ok := unirOctetos(hijos[2]); ok {
			hijos[2] = der([]byte{0x80}, junto)
		}
	}
	return der(tag, bytes.Join(hijos, nil)), pos, nil
}

// unirOctetos joins the content of a constructed element whose children
// are all OCTET STRINGs.
func unirOctetos(el []byte) ([]byte, bool) {
	_, contenido := partes(el)
	var out bytes.Buffer
	for len(contenido) > 0 {
		h, n, err := leerElemento(contenido)
		if err != nil || h[0] != 0x04 {
			return nil, false
		}
		_, c := partes(h)
		out.Write(c)
		contenido = contenido[n:]
	}
	return out.Bytes(), true
}

// der encodes tag + definite length + content.
func der(tag, contenido []byte) []byte {
	var out bytes.Buffer
	out.Write(tag)
	n := len(contenido)
	switch {
	case n < 0x80:
		out.WriteByte(byte(n))
	default:
		var lb []byte
		for x := n; x > 0; x >>= 8 {
			lb = append([]byte{byte(x)}, lb...)
		}
		out.WriteByte(0x80 | byte(len(lb)))
		out.Write(lb)
	}
	out.Write(contenido)
	return out.Bytes()
}

// partes splits a DER element (single-byte tag) into tag and content.
func partes(el []byte) (byte, []byte) {
	l := int(el[1])
	i := 2
	if l > 0x80 {
		n := l & 0x7f
		l = 0
		for _, c := range el[2 : 2+n] {
			l = l<<8 | int(c)
		}
		i += n
	}
	return el[0], el[i : i+l]
}
