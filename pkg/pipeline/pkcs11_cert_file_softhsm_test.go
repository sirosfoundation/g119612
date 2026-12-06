//go:build softhsm

package pipeline

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ThalesGroup/crypto11"
	"github.com/beevik/etree"
	"github.com/sirosfoundation/g119612/pkg/dsig"
	"github.com/sirosfoundation/g119612/pkg/dsig/test"
	"github.com/sirosfoundation/g119612/pkg/etsi119602"
	"github.com/sirosfoundation/g119612/pkg/jws"
	"github.com/sirosfoundation/g119612/pkg/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// certFileFixture is a SoftHSM token holding one EC key pair and no
// certificate object, plus PEM files for that key.
type certFileFixture struct {
	helper   *test.SoftHSMTestHelper
	uri      string
	keyLabel string
	keyID    string
	tokenPub crypto.PublicKey

	// selfSignedFile holds a self-signed certificate for the token key.
	selfSigned     *x509.Certificate
	selfSignedFile string

	// chainFile holds a leaf for the token key issued by a software CA,
	// followed by that CA.
	leaf, ca  *x509.Certificate
	chainFile string

	// otherFile holds a certificate for an unrelated key.
	otherFile string
}

// newCertFileFixture creates the fixture with an EC P-256 token key.
func newCertFileFixture(t *testing.T) *certFileFixture {
	t.Helper()
	return newCertFileFixtureWithKey(t, "EC:prime256v1")
}

func newCertFileFixtureWithKey(t *testing.T, keyType string) *certFileFixture {
	t.Helper()
	helper := test.SkipIfSoftHSMUnavailable(t)
	require.NoError(t, helper.Setup())
	t.Cleanup(func() { _ = helper.Cleanup() })

	f := &certFileFixture{helper: helper, keyLabel: "list-signing-key", keyID: "0a"}
	require.NoError(t, helper.GenerateKeyPair(f.keyLabel, f.keyID, keyType))
	f.uri = helper.GetPKCS11URI()

	config := dsig.ExtractPKCS11Config(f.uri)
	require.NotNil(t, config)
	cert, pemBytes, err := dsig.SelfSignCertificate(config, dsig.SelfSignedCertOptions{
		KeyLabel: f.keyLabel,
		KeyID:    f.keyID,
		Subject:  pkix.Name{CommonName: "List Signer"},
		Validity: 24 * time.Hour,
	})
	require.NoError(t, err)
	f.selfSigned = cert
	f.tokenPub = cert.PublicKey

	dir := t.TempDir()
	f.selfSignedFile = filepath.Join(dir, "self-signed.pem")
	require.NoError(t, os.WriteFile(f.selfSignedFile, pemBytes, 0600))

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	f.ca = issueCert(t, "Test CA", true, &caKey.PublicKey, nil, caKey)
	f.leaf = issueCert(t, "List Signer", false, f.tokenPub, f.ca, caKey)
	f.chainFile = filepath.Join(dir, "chain.pem")
	require.NoError(t, os.WriteFile(f.chainFile, append(pemCert(f.leaf), pemCert(f.ca)...), 0600))

	otherKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	f.otherFile = filepath.Join(dir, "other.pem")
	require.NoError(t, os.WriteFile(f.otherFile, pemCert(issueCert(t, "Other", true, &otherKey.PublicKey, nil, otherKey)), 0600))

	return f
}

func (f *certFileFixture) args(certArg string) []string {
	return []string{f.uri, f.keyLabel, certArg, f.keyID}
}

func issueCert(t *testing.T, cn string, isCA bool, pub crypto.PublicKey, parent *x509.Certificate, signer crypto.Signer) *x509.Certificate {
	t.Helper()
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  isCA,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
	}
	if parent == nil {
		parent = tmpl
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return cert
}

func pemCert(c *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
}

// jwsX5C returns the DER certificates of a compact JWS's x5c header.
func jwsX5C(t *testing.T, compact string) [][]byte {
	t.Helper()
	parts := strings.Split(compact, ".")
	require.Len(t, parts, 3)
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	require.NoError(t, err)
	var hdr struct {
		X5C []string `json:"x5c"`
	}
	require.NoError(t, json.Unmarshal(raw, &hdr))
	var out [][]byte
	for _, c := range hdr.X5C {
		der, err := base64.StdEncoding.DecodeString(c)
		require.NoError(t, err)
		out = append(out, der)
	}
	return out
}

// xmlKeyInfoCerts returns the DER certificates in the signature's
// KeyInfo/X509Data, in document order.
func xmlKeyInfoCerts(t *testing.T, signed []byte) [][]byte {
	t.Helper()
	doc := etree.NewDocument()
	require.NoError(t, doc.ReadFromBytes(signed))
	var out [][]byte
	for _, el := range doc.FindElements("//X509Data/X509Certificate") {
		der, err := base64.StdEncoding.DecodeString(strings.TrimSpace(el.Text()))
		require.NoError(t, err)
		out = append(out, der)
	}
	return out
}

const certFileTestXML = `<Doc><Value>signed with a token key and a file certificate</Value></Doc>`

func TestPKCS11CertFile_JWS(t *testing.T) {
	f := newCertFileFixture(t)

	t.Run("chain", func(t *testing.T) {
		signer, err := createLoTESigner(f.args("file:" + f.chainFile))
		require.NoError(t, err)
		defer closeSigner(signer)
		compact, err := signer.Sign([]byte(`{"hello":"world"}`))
		require.NoError(t, err)

		payload, err := jws.NewCertVerifier(f.leaf).Verify(compact)
		require.NoError(t, err)
		assert.Equal(t, `{"hello":"world"}`, string(payload))
		assert.Equal(t, [][]byte{f.leaf.Raw, f.ca.Raw}, jwsX5C(t, compact))
	})

	t.Run("self-signed", func(t *testing.T) {
		signer, err := createLoTESigner(f.args("file:" + f.selfSignedFile))
		require.NoError(t, err)
		defer closeSigner(signer)
		compact, err := signer.Sign([]byte(`{}`))
		require.NoError(t, err)
		_, err = jws.NewCertVerifier(f.selfSigned).Verify(compact)
		require.NoError(t, err)
		assert.Equal(t, [][]byte{f.selfSigned.Raw}, jwsX5C(t, compact))
	})
}

func TestPKCS11CertFile_XAdES(t *testing.T) {
	f := newCertFileFixture(t)
	signer, err := createXMLSigner(f.args("file:" + f.chainFile))
	require.NoError(t, err)
	defer closeSigner(signer)
	signed, err := signer.Sign([]byte(certFileTestXML))
	require.NoError(t, err)

	_, err = dsig.VerifyXMLSignature(signed, []*x509.Certificate{f.leaf})
	require.NoError(t, err)
	assert.Equal(t, [][]byte{f.leaf.Raw, f.ca.Raw}, xmlKeyInfoCerts(t, signed))
}

// Plain XML-DSig with a PKCS#11 key is RSA only (goxmldsig picks RSA-SHA*
// for any PKCS#11 signer), so this uses an RSA token key.
func TestPKCS11CertFile_PlainXMLDSig(t *testing.T) {
	f := newCertFileFixtureWithKey(t, "rsa:2048")
	signer := dsig.NewPKCS11Signer(dsig.ExtractPKCS11Config(f.uri), f.keyLabel, "")
	signer.SetKeyID(f.keyID)
	signer.SetCertFile(f.chainFile)
	signer.SetXAdES(false)
	defer closeSigner(signer)
	signed, err := signer.Sign([]byte(certFileTestXML))
	require.NoError(t, err)

	_, err = dsig.VerifyXMLSignature(signed, []*x509.Certificate{f.leaf})
	require.NoError(t, err)
	assert.Equal(t, [][]byte{f.leaf.Raw, f.ca.Raw}, xmlKeyInfoCerts(t, signed))
}

func TestPKCS11CertFile_PublishTSL(t *testing.T) {
	f := newCertFileFixture(t)
	dir := t.TempDir()
	tslFile := filepath.Join(dir, "tsl.xml")
	loadSampleTSL(t, tslFile)
	pl := &Pipeline{Logger: logging.NewLogger(logging.ErrorLevel)}
	ctx, err := SetFetchOptions(pl, NewContext())
	require.NoError(t, err)
	ctx, err = LoadTSL(pl, ctx, tslFile)
	require.NoError(t, err)

	out := filepath.Join(dir, "out")
	require.NoError(t, os.MkdirAll(out, 0755))
	_, err = PublishTSL(pl, ctx, out, f.uri, f.keyLabel, "file:"+f.chainFile, f.keyID)
	require.NoError(t, err)

	signed, err := os.ReadFile(filepath.Join(out, "tsl-0.xml"))
	require.NoError(t, err)
	_, err = dsig.VerifyXMLSignature(signed, []*x509.Certificate{f.leaf})
	require.NoError(t, err)
	assert.Equal(t, [][]byte{f.leaf.Raw, f.ca.Raw}, xmlKeyInfoCerts(t, signed))
}

func TestPKCS11CertFile_PublishLoTE(t *testing.T) {
	f := newCertFileFixture(t)
	ctx := NewContext()
	ctx.EnsureLoTEs()
	ctx.LoTEs.Push(minimalLoTEForSigning())

	out := t.TempDir()
	_, err := PublishLoTE(nil, ctx, out, f.uri, f.keyLabel, "file:"+f.chainFile, f.keyID, "xml")
	require.NoError(t, err)

	jsonSigned, err := os.ReadFile(filepath.Join(out, "lote-SE.json.jws"))
	require.NoError(t, err)
	_, err = jws.NewCertVerifier(f.leaf).Verify(strings.TrimSpace(string(jsonSigned)))
	require.NoError(t, err)

	xmlSigned, err := os.ReadFile(filepath.Join(out, "lote-SE.xml"))
	require.NoError(t, err)
	_, err = dsig.VerifyXMLSignature(xmlSigned, []*x509.Certificate{f.leaf})
	require.NoError(t, err)
}

func TestPKCS11CertFile_MismatchedCertRefused(t *testing.T) {
	f := newCertFileFixture(t)

	jsonSigner, err := createLoTESigner(f.args("file:" + f.otherFile))
	require.NoError(t, err)
	defer closeSigner(jsonSigner)
	_, err = jsonSigner.Sign([]byte(`{}`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), f.otherFile)
	assert.Contains(t, err.Error(), f.keyLabel)

	xmlSigner, err := createXMLSigner(f.args("file:" + f.otherFile))
	require.NoError(t, err)
	defer closeSigner(xmlSigner)
	_, err = xmlSigner.Sign([]byte(certFileTestXML))
	require.Error(t, err)
	assert.Contains(t, err.Error(), f.otherFile)
	assert.Contains(t, err.Error(), f.keyLabel)

	// Nothing is published, for a LoTE or a LoTL (publish-lotl).
	for name, ctx := range map[string]*Context{"lote": NewContext(), "lotl": NewContext()} {
		t.Run("publish "+name, func(t *testing.T) {
			if name == "lote" {
				ctx.EnsureLoTEs()
				ctx.LoTEs.Push(minimalLoTEForSigning())
			} else {
				ctx.EnsureLoTLs()
				ctx.LoTLs.Push(validLoTL())
			}
			out := t.TempDir()
			_, err := PublishLoTE(nil, ctx, out, f.uri, f.keyLabel, "file:"+f.otherFile, f.keyID, "xml")
			require.Error(t, err)
			assert.Contains(t, err.Error(), f.otherFile)
			entries, err := os.ReadDir(out)
			require.NoError(t, err)
			assert.Empty(t, entries)
		})
	}
}

func TestPKCS11CertFile_MissingFileRefused(t *testing.T) {
	f := newCertFileFixture(t)
	missing := filepath.Join(t.TempDir(), "absent.pem")

	jsonSigner, err := createLoTESigner(f.args("file:" + missing))
	require.NoError(t, err)
	defer closeSigner(jsonSigner)
	_, err = jsonSigner.Sign([]byte(`{}`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), missing)

	xmlSigner, err := createXMLSigner(f.args("file:" + missing))
	require.NoError(t, err)
	defer closeSigner(xmlSigner)
	_, err = xmlSigner.Sign([]byte(certFileTestXML))
	require.Error(t, err)
	assert.Contains(t, err.Error(), missing)
}

// The label-based path is unchanged: the certificate comes from the token.
func TestPKCS11CertLabel_Unchanged(t *testing.T) {
	helper := test.SkipIfSoftHSMUnavailable(t)
	require.NoError(t, helper.Setup())
	t.Cleanup(func() { _ = helper.Cleanup() })
	require.NoError(t, helper.GenerateAndImportTestCert("label-key", "label-cert", "02"))
	uri := helper.GetPKCS11URI()

	p11, err := crypto11.Configure(dsig.ExtractPKCS11Config(uri))
	require.NoError(t, err)
	defer func() { _ = p11.Close() }()
	tokenCert, err := p11.FindCertificate([]byte{0x02}, []byte("label-cert"), nil)
	require.NoError(t, err)
	require.NotNil(t, tokenCert)

	args := []string{uri, "label-key", "label-cert", "02"}
	jsonSigner, err := createLoTESigner(args)
	require.NoError(t, err)
	defer closeSigner(jsonSigner)
	compact, err := jsonSigner.Sign([]byte(`{}`))
	require.NoError(t, err)
	assert.Equal(t, [][]byte{tokenCert.Raw}, jwsX5C(t, compact))

	xmlSigner, err := createXMLSigner(args)
	require.NoError(t, err)
	defer closeSigner(xmlSigner)
	signed, err := xmlSigner.Sign([]byte(certFileTestXML))
	require.NoError(t, err)
	assert.Equal(t, [][]byte{tokenCert.Raw}, xmlKeyInfoCerts(t, signed))
}

func minimalLoTEForSigning() *etsi119602.ListOfTrustedEntities {
	return &etsi119602.ListOfTrustedEntities{
		ListAndSchemeInformation: etsi119602.ListAndSchemeInformation{
			LoTEVersionIdentifier: 1,
			LoTESequenceNumber:    1,
			LoTEType:              etsi119602.LoTETypeWRPACProviders,
			SchemeOperatorName:    etsi119602.NameSet{{Lang: "en", Value: "Test Operator"}},
			SchemeTerritory:       "SE",
			ListIssueDateTime:     time.Now().UTC().Format(time.RFC3339),
			NextUpdate:            time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339),
		},
	}
}
