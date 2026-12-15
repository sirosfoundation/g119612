// Package tokenkey opens a signing key held in a PKCS#11 token through
// go-cryptoutil's pkcs11pool and finds the certificate that goes with it.
// The XML-DSIG and JWS PKCS#11 signers share it.
package tokenkey

import (
	"context"
	"crypto"
	"crypto/x509"
	"errors"
	"fmt"
	"sync"

	"github.com/ThalesGroup/crypto11"
	"github.com/miekg/pkcs11"
	"github.com/sirosfoundation/g119612/pkg/utils/x509util"
	"github.com/sirosfoundation/go-cryptoutil/pkcs11pool"
)

// PoolConfig converts the module configuration the signers take to
// pkcs11pool's. It needs a module path and a token label or slot number,
// and refuses settings pkcs11pool cannot honour, so a token is never chosen
// by default.
func PoolConfig(c *crypto11.Config) (pkcs11pool.Config, error) {
	if c == nil || c.Path == "" {
		return pkcs11pool.Config{}, fmt.Errorf("PKCS#11 configuration needs a module path")
	}
	if c.TokenSerial != "" {
		return pkcs11pool.Config{}, fmt.Errorf("PKCS#11 token selection by serial number is not supported: use a token label or slot")
	}
	pc := pkcs11pool.Config{ModulePath: c.Path, PIN: c.Pin, TokenLabel: c.TokenLabel, PoolSize: 1}
	switch {
	case c.TokenLabel != "":
	case c.SlotNumber != nil && *c.SlotNumber >= 0:
		pc.SlotID = uint(*c.SlotNumber)
	case c.SlotNumber != nil:
		return pkcs11pool.Config{}, fmt.Errorf("PKCS#11 slot number %d is negative", *c.SlotNumber)
	default:
		return pkcs11pool.Config{}, fmt.Errorf("PKCS#11 configuration needs a token label or slot number")
	}
	return pc, nil
}

// modules holds each loaded PKCS#11 module with a count of the open keys
// using it. A module is initialized once per process and finalized when its
// last key closes, so two signers on one module never finalize each other.
var (
	modulesMu sync.Mutex
	modules   = map[string]*module{}
)

type module struct {
	ctx  *pkcs11.Ctx
	refs int
	// owned is false when the module was already initialized by someone
	// else in this process (for example crypto11); it is then never
	// finalized here.
	owned bool
}

func acquireModule(path string) (*pkcs11.Ctx, error) {
	modulesMu.Lock()
	defer modulesMu.Unlock()
	if m, ok := modules[path]; ok {
		m.refs++
		return m.ctx, nil
	}
	ctx := pkcs11.New(path)
	if ctx == nil {
		return nil, fmt.Errorf("failed to load PKCS#11 module %s", path)
	}
	owned := true
	if err := ctx.Initialize(); err != nil {
		var perr pkcs11.Error
		if !errors.As(err, &perr) || perr != pkcs11.CKR_CRYPTOKI_ALREADY_INITIALIZED {
			ctx.Destroy()
			return nil, fmt.Errorf("failed to initialize PKCS#11 module %s: %w", path, err)
		}
		owned = false
	}
	modules[path] = &module{ctx: ctx, refs: 1, owned: owned}
	return ctx, nil
}

func releaseModule(path string) {
	modulesMu.Lock()
	defer modulesMu.Unlock()
	m, ok := modules[path]
	if !ok {
		return
	}
	if m.refs--; m.refs > 0 {
		return
	}
	delete(modules, path)
	if m.owned {
		_ = m.ctx.Finalize()
	}
	m.ctx.Destroy()
}

// Key is a token signing key and the pool it was found through.
type Key struct {
	module string
	pool   *pkcs11pool.Pool
	Signer *pkcs11pool.Signer
	label  string
	id     []byte
}

// Open connects to the token and finds the key pair with both the label and
// the ID.
func Open(c *crypto11.Config, label string, id []byte) (*Key, error) {
	pc, err := PoolConfig(c)
	if err != nil {
		return nil, err
	}
	ctx, err := acquireModule(pc.ModulePath)
	if err != nil {
		return nil, err
	}
	pool, err := pkcs11pool.NewWithCtx(ctx, pc)
	if err != nil {
		releaseModule(pc.ModulePath)
		return nil, fmt.Errorf("failed to open PKCS#11 token: %w", err)
	}
	signer, err := pkcs11pool.NewSigner(pool, pkcs11pool.KeyByLabelAndID(label, id))
	if err != nil {
		_ = pool.Close()
		releaseModule(pc.ModulePath)
		return nil, fmt.Errorf("failed to find private key with label %q and ID %x: %w", label, id, err)
	}
	return &Key{module: pc.ModulePath, pool: pool, Signer: signer, label: label, id: id}, nil
}

// Chain returns the signing certificate, leaf first: from certFile when set
// (with the rest of its chain), otherwise from the token by certLabel and the
// key's ID. Either way the certificate must certify the key that signs.
func (k *Key) Chain(certFile, certLabel string) ([]*x509.Certificate, error) {
	pub := k.Signer.Public()
	if certFile != "" {
		return x509util.LoadCertificateChainForKey(certFile, pub,
			fmt.Sprintf("token key %q (ID %x)", k.label, k.id))
	}
	cert, err := k.pool.GetCertificateFor(context.Background(), pkcs11pool.KeyByLabelAndID(certLabel, k.id), pub)
	if err != nil {
		return nil, fmt.Errorf("failed to find certificate with label %q and ID %x for the signing key: %w", certLabel, k.id, err)
	}
	return []*x509.Certificate{cert}, nil
}

// Public returns the key's public key.
func (k *Key) Public() crypto.PublicKey { return k.Signer.Public() }

// Close releases the token sessions, and the module when no other open key
// uses it. Closing twice is harmless.
func (k *Key) Close() error {
	if k.pool == nil {
		return nil
	}
	err := k.pool.Close()
	k.pool = nil
	releaseModule(k.module)
	return err
}
