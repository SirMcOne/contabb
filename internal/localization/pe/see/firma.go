package see

import (
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/beevik/etree"
	dsig "github.com/russellhaering/goxmldsig"
	"software.sslmate.com/src/go-pkcs12"
)

// Certificado is the signing certificate of a company (.pfx / .p12).
type Certificado struct {
	key  *rsa.PrivateKey
	cert *x509.Certificate
}

// LeerPFX opens a PKCS#12 file with its password.
func LeerPFX(data []byte, clave string) (*Certificado, error) {
	key, cert, _, err := pkcs12.DecodeChain(data, clave)
	if err != nil && (strings.Contains(err.Error(), "not DER") || strings.Contains(err.Error(), "indefinite length")) {
		// BER file (Windows, keytool): rewrite as DER and try again
		conv, cerr := pfxADER(data, clave)
		if errors.Is(cerr, ErrClavePFX) {
			return nil, cerr
		}
		if cerr != nil {
			return nil, fmt.Errorf("el certificado tiene un formato que no se pudo convertir (%v); expórtelo de nuevo con OpenSSL", cerr)
		}
		key, cert, _, err = pkcs12.DecodeChain(conv, clave)
	}
	if err != nil {
		return nil, fmt.Errorf("no se pudo abrir el certificado (¿clave incorrecta?): %w", err)
	}
	rk, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("el certificado no tiene una clave RSA")
	}
	return &Certificado{key: rk, cert: cert}, nil
}

// NuevoCertificado wraps a key and certificate (tests and self-signed
// certificates for SUNAT's beta environment).
func NuevoCertificado(key *rsa.PrivateKey, cert *x509.Certificate) *Certificado {
	return &Certificado{key: key, cert: cert}
}

func (c *Certificado) GetKeyPair() (*rsa.PrivateKey, []byte, error) { return c.key, c.cert.Raw, nil }

func (c *Certificado) Titular() string  { return c.cert.Subject.CommonName }
func (c *Certificado) Vence() time.Time { return c.cert.NotAfter }
func (c *Certificado) Vigente() bool {
	return time.Now().Before(c.cert.NotAfter) && time.Now().After(c.cert.NotBefore)
}

// Firmar signs a UBL document (enveloped XMLDSig, RSA-SHA256, exclusive
// canonicalization) and places the signature in ext:ExtensionContent as
// SUNAT requires. It returns the signed XML and the digest value, which
// is the voucher's hash for the printed representation.
func Firmar(doc *etree.Document, cert *Certificado) ([]byte, string, error) {
	root := doc.Root()
	ext := root.FindElement("./ext:UBLExtensions/ext:UBLExtension/ext:ExtensionContent")
	if ext == nil {
		return nil, "", errors.New("el XML no tiene ext:ExtensionContent")
	}
	ctx := dsig.NewDefaultSigningContext(cert)
	ctx.Canonicalizer = dsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList("")
	if err := ctx.SetSignatureMethod(dsig.RSASHA256SignatureMethod); err != nil {
		return nil, "", err
	}
	sig, err := ctx.ConstructSignature(root.Copy(), true) // canonicalization rewrites the tree it gets
	if err != nil {
		return nil, "", fmt.Errorf("no se pudo firmar: %w", err)
	}
	sig.CreateAttr("Id", "SignatureSP")
	ext.AddChild(sig)
	digest := ""
	if d := sig.FindElement(".//DigestValue"); d != nil {
		digest = d.Text()
	}
	doc.WriteSettings.CanonicalEndTags = false
	out, err := doc.WriteToBytes()
	return out, digest, err
}
