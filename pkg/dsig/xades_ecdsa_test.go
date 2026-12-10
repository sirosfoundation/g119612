package dsig

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/beevik/etree"
)

func TestEnsureP1363Signature_ECDSA_P256(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	digest := sha256.Sum256([]byte("test data"))
	derSig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatalf("SignASN1: %v", err)
	}

	p1363, err := ensureP1363Signature(derSig, &key.PublicKey)
	if err != nil {
		t.Fatalf("ensureP1363Signature: %v", err)
	}

	if len(p1363) != 64 {
		t.Fatalf("P1363 signature length: got %d, want 64", len(p1363))
	}

	// Verify the P1363 signature by extracting r and s
	r := new(big.Int).SetBytes(p1363[:32])
	s := new(big.Int).SetBytes(p1363[32:])
	if !ecdsa.Verify(&key.PublicKey, digest[:], r, s) {
		t.Fatal("P1363 signature does not verify")
	}
}

func TestEnsureP1363Signature_RSA_Passthrough(t *testing.T) {
	raw := []byte("not-an-ecdsa-key")
	// For RSA (nil ECDSA key), should pass through unchanged
	type fakeRSAKey struct{}
	result, err := ensureP1363Signature(raw, &fakeRSAKey{})
	if err != nil {
		t.Fatalf("ensureP1363Signature with non-ECDSA key: %v", err)
	}
	if string(result) != string(raw) {
		t.Fatal("non-ECDSA signature should pass through unchanged")
	}
}

func TestP1363ToDER_Roundtrip(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	digest := sha256.Sum256([]byte("roundtrip test"))
	derSig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatalf("SignASN1: %v", err)
	}

	// DER → P1363
	p1363, err := ensureP1363Signature(derSig, &key.PublicKey)
	if err != nil {
		t.Fatalf("ensureP1363Signature: %v", err)
	}

	// P1363 → DER
	derAgain, err := p1363ToDER(p1363, elliptic.P256())
	if err != nil {
		t.Fatalf("p1363ToDER: %v", err)
	}

	// Verify the round-tripped DER signature
	var sig ecdsaDERSignature
	if _, err := asn1.Unmarshal(derAgain, &sig); err != nil {
		t.Fatalf("Unmarshal round-tripped DER: %v", err)
	}
	if !ecdsa.Verify(&key.PublicKey, digest[:], sig.R, sig.S) {
		t.Fatal("round-tripped DER signature does not verify")
	}
}

func generateECDSACert(t *testing.T) (*ecdsa.PrivateKey, *x509.Certificate) {
	t.Helper()
	return generateECDSACertOn(t, elliptic.P256())
}

func generateECDSACertOn(t *testing.T, curve elliptic.Curve) (*ecdsa.PrivateKey, *x509.Certificate) {
	t.Helper()

	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "XAdES ECDSA Test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}

	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}

	return key, cert
}

func TestSignXMLWithXAdES_ECDSA(t *testing.T) {
	key, cert := generateECDSACert(t)

	xmlData := []byte(`<Root xmlns="urn:test"><Value>hello</Value></Root>`)

	signed, err := SignXMLWithXAdES(xmlData, key, cert)
	if err != nil {
		t.Fatalf("SignXMLWithXAdES: %v", err)
	}

	if len(signed) == 0 {
		t.Fatal("signed output is empty")
	}

	// Verify the signature using our verifier
	certs := []*x509.Certificate{cert}
	if _, err := VerifyXMLSignature(signed, certs); err != nil {
		t.Fatalf("VerifyXMLSignature failed: %v", err)
	}
}

// TestSignXMLWithXAdES_ECDSA_HashFollowsCurve signs with a key on each curve
// and checks that the SignatureMethod names the hash of that curve size and
// that the signature verifies.
func TestSignXMLWithXAdES_ECDSA_HashFollowsCurve(t *testing.T) {
	for _, tc := range []struct {
		curve  elliptic.Curve
		alg    string
		sigLen int
	}{
		{elliptic.P256(), "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha256", 64},
		{elliptic.P384(), "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha384", 96},
		{elliptic.P521(), "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha512", 132},
	} {
		t.Run(tc.curve.Params().Name, func(t *testing.T) {
			key, cert := generateECDSACertOn(t, tc.curve)
			signed, err := SignXMLWithXAdES([]byte(`<Root xmlns="urn:test"><Value>hello</Value></Root>`), key, cert)
			if err != nil {
				t.Fatalf("SignXMLWithXAdES: %v", err)
			}
			doc := etree.NewDocument()
			if err := doc.ReadFromBytes(signed); err != nil {
				t.Fatalf("parse signed XML: %v", err)
			}
			method := doc.FindElement("//SignatureMethod")
			if method == nil {
				t.Fatal("no SignatureMethod")
			}
			if got := method.SelectAttrValue("Algorithm", ""); got != tc.alg {
				t.Errorf("SignatureMethod = %s, want %s", got, tc.alg)
			}
			value := doc.FindElement("//SignatureValue")
			if value == nil {
				t.Fatal("no SignatureValue")
			}
			raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(value.Text()), ""))
			if err != nil {
				t.Fatalf("decode SignatureValue: %v", err)
			}
			if len(raw) != tc.sigLen {
				t.Errorf("SignatureValue is %d bytes, want %d (r||s)", len(raw), tc.sigLen)
			}
			if _, err := VerifyXMLSignature(signed, []*x509.Certificate{cert}); err != nil {
				t.Fatalf("VerifyXMLSignature: %v", err)
			}
		})
	}
}
