package dsig

import (
	"crypto"
	"crypto/x509"
	"fmt"
	"io"

	"github.com/beevik/etree"
	xmldsig "github.com/russellhaering/goxmldsig"
)

// p1363Signer turns the DER ECDSA signature of a crypto.Signer into the raw
// r||s value XML-DSIG requires (RFC 4050, RFC 6931 §2.3.6).
type p1363Signer struct {
	crypto.Signer
}

func (s p1363Signer) Sign(rand io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	der, err := s.Signer.Sign(rand, digest, opts)
	if err != nil {
		return nil, err
	}
	return ensureP1363Signature(der, s.Public())
}

// signXMLPlainECDSA signs xmlData with an enveloped XML-DSIG signature (no
// XAdES properties) using an ECDSA key. The signature method and digest follow
// the curve, as for XAdES (see signatureAlgorithm): ecdsa-sha256 for P-256,
// ecdsa-sha384 for P-384, ecdsa-sha512 for P-521. chain is the certificate
// chain, leaf first, for KeyInfo.
func signXMLPlainECDSA(xmlData []byte, key crypto.Signer, chain []*x509.Certificate) ([]byte, error) {
	sigAlg, _, err := signatureAlgorithm(key.Public())
	if err != nil {
		return nil, err
	}
	certs := make([][]byte, len(chain))
	for i, c := range chain {
		certs[i] = c.Raw
	}
	ctx, err := xmldsig.NewSigningContext(p1363Signer{key}, certs)
	if err != nil {
		return nil, err
	}
	ctx.Canonicalizer = xmldsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList("")
	if err := ctx.SetSignatureMethod(sigAlg); err != nil {
		return nil, fmt.Errorf("setting signature method: %w", err)
	}

	doc := etree.NewDocument()
	if err := doc.ReadFromBytes(xmlData); err != nil {
		return nil, err
	}
	signed, err := ctx.SignEnveloped(doc.Root())
	if err != nil {
		return nil, err
	}
	out := etree.NewDocument()
	out.SetRoot(signed)
	return out.WriteToBytes()
}
