// Package tokenkey opens a signing key held in a PKCS#11 token through
// go-cryptoutil's pkcs11pool and finds the certificate that goes with it.
// The XML-DSIG and JWS PKCS#11 signers share it.
package tokenkey

import (
	"bytes"
	"context"
	"crypto"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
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
	// A bare library name is found by the dynamic loader, so it cannot be
	// matched to the same module named by its path.
	if !strings.ContainsRune(c.Path, filepath.Separator) {
		return pkcs11pool.Config{}, fmt.Errorf("PKCS#11 module %q must be given as a path, not a bare library name", c.Path)
	}
	if c.TokenSerial != "" {
		return pkcs11pool.Config{}, fmt.Errorf("PKCS#11 token selection by serial number is not supported: use a token label or slot")
	}
	if c.TokenLabel != "" && c.SlotNumber != nil {
		return pkcs11pool.Config{}, fmt.Errorf("PKCS#11 configuration names both a token label and a slot: use one")
	}
	// pkcs11pool always logs in as the normal user.
	if c.LoginNotSupported {
		return pkcs11pool.Config{}, fmt.Errorf("PKCS#11 tokens without login are not supported")
	}
	if c.PoolWaitTimeout != 0 {
		return pkcs11pool.Config{}, fmt.Errorf("PKCS#11 session wait timeout is not supported")
	}
	if c.UserType != 0 && c.UserType != crypto11.DefaultUserType {
		return pkcs11pool.Config{}, fmt.Errorf("PKCS#11 user type %#x is not supported: only the normal user (CKU_USER) can sign", c.UserType)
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
// Modules are keyed by their resolved path, so a symlink and its target
// share one count.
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

// modulePath maps every alias of a module file, relative, absolute or
// through a symlink, to one absolute path.
func modulePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		return r
	}
	return abs
}

// Exclusive runs fn while no key of this package has the module at path
// open, and keeps keys from opening it until fn returns. Code that opens the
// module through crypto11, which keeps its own module registry and would
// otherwise finalize the module under an open key or fail to initialize it,
// runs inside Exclusive. It refuses when a key has the module open.
func Exclusive(path string, fn func() error) error {
	modulesMu.Lock()
	defer modulesMu.Unlock()
	if _, ok := modules[modulePath(path)]; ok {
		return fmt.Errorf("PKCS#11 module %s is in use by an open signing key", path)
	}
	return fn()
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

// Key is a token signing key and the pool it was found through. It is a
// crypto.Signer. Close waits for signatures and certificate lookups in
// progress, and the key refuses to sign once closed.
type Key struct {
	mu     sync.RWMutex
	module string
	pool   *pkcs11pool.Pool
	signer *pkcs11pool.Signer
	pub    crypto.PublicKey
	label  string
	id     []byte
}

// ErrClosed is returned by a Key used after Close.
var ErrClosed = errors.New("PKCS#11 key is closed")

// Open connects to the token and finds the key pair with both the label and
// the ID.
func Open(c *crypto11.Config, label string, id []byte) (*Key, error) {
	if label == "" && len(id) == 0 {
		return nil, fmt.Errorf("PKCS#11 key needs a label or an ID")
	}
	pc, err := PoolConfig(c)
	if err != nil {
		return nil, err
	}
	// The selector reads the ID on every signature: keep a copy the caller
	// cannot change. An empty ID selects by label alone, as crypto11 did,
	// rather than only keys whose ID is empty.
	if len(id) == 0 {
		id = nil
	} else {
		id = bytes.Clone(id)
	}
	pc.ModulePath = modulePath(pc.ModulePath)
	ctx, err := acquireModule(pc.ModulePath)
	if err != nil {
		return nil, err
	}
	pool, err := pkcs11pool.NewWithCtx(ctx, pc)
	if err != nil {
		releaseModule(pc.ModulePath)
		return nil, fmt.Errorf("failed to open PKCS#11 token: %w", err)
	}
	sel := pkcs11pool.KeyByLabelAndID(label, id)
	if sel, err = uniqueKeyPair(pool, sel); err != nil {
		_ = pool.Close()
		releaseModule(pc.ModulePath)
		return nil, fmt.Errorf("PKCS#11 key with label %q and ID %x: %w", label, id, err)
	}
	id = sel.ID
	signer, err := pkcs11pool.NewSigner(pool, sel)
	if err != nil {
		if missingPublicKey(pool, sel) {
			err = fmt.Errorf("the token has the private key but no public-key object with the same label and ID, which signing needs: %w", err)
		}
		_ = pool.Close()
		releaseModule(pc.ModulePath)
		return nil, fmt.Errorf("failed to find key pair with label %q and ID %x: %w", label, id, err)
	}
	return &Key{module: pc.ModulePath, pool: pool, signer: signer, pub: signer.Public(), label: label, id: id}, nil
}

// uniqueKeyPair refuses a selector that matches more than one private key
// or more than one public key, so the public key a Signer holds and the
// private key that signs are one pair. Without an ID it pins the selector
// to the private key's ID. A selector matching no private key is refused;
// a missing public key is left for NewSigner to report.
func uniqueKeyPair(pool *pkcs11pool.Pool, sel pkcs11pool.KeySelector) (pkcs11pool.KeySelector, error) {
	sess, err := pool.Acquire(context.Background())
	if err != nil {
		return sel, err
	}
	defer pool.Release(sess)
	privs, err := findObjects(pool.Ctx(), sess, pkcs11.CKO_PRIVATE_KEY, sel)
	if err != nil {
		return sel, err
	}
	pubs, err := findObjects(pool.Ctx(), sess, pkcs11.CKO_PUBLIC_KEY, sel)
	if err != nil {
		return sel, err
	}
	if len(privs) == 0 {
		return sel, fmt.Errorf("no private key matches")
	}
	if len(privs) > 1 || len(pubs) > 1 {
		return sel, fmt.Errorf("more than one key pair matches: give a label and an ID that select one")
	}
	if sel.ID == nil {
		attrs, err := pool.Ctx().GetAttributeValue(sess, privs[0], []*pkcs11.Attribute{pkcs11.NewAttribute(pkcs11.CKA_ID, nil)})
		if err != nil {
			return sel, fmt.Errorf("read the private key's ID: %w", err)
		}
		if len(attrs) == 1 && len(attrs[0].Value) > 0 {
			sel.ID = attrs[0].Value
		}
	}
	return sel, nil
}

// findObjects returns up to two objects of class matching sel: enough to
// tell one from several. A module may return fewer handles per call than
// asked for, so it reads until it has two or the search is exhausted.
func findObjects(ctx *pkcs11.Ctx, sess pkcs11.SessionHandle, class uint, sel pkcs11pool.KeySelector) ([]pkcs11.ObjectHandle, error) {
	template := []*pkcs11.Attribute{pkcs11.NewAttribute(pkcs11.CKA_CLASS, class)}
	if sel.Label != "" {
		template = append(template, pkcs11.NewAttribute(pkcs11.CKA_LABEL, sel.Label))
	}
	if sel.ID != nil {
		template = append(template, pkcs11.NewAttribute(pkcs11.CKA_ID, sel.ID))
	}
	if err := ctx.FindObjectsInit(sess, template); err != nil {
		return nil, fmt.Errorf("find objects: %w", err)
	}
	defer func() { _ = ctx.FindObjectsFinal(sess) }()
	return upToTwo(func(max int) ([]pkcs11.ObjectHandle, error) {
		h, _, err := ctx.FindObjects(sess, max)
		return h, err
	})
}

// upToTwo calls next until it has two handles or next returns none.
func upToTwo(next func(max int) ([]pkcs11.ObjectHandle, error)) ([]pkcs11.ObjectHandle, error) {
	var handles []pkcs11.ObjectHandle
	for len(handles) < 2 {
		batch, err := next(2 - len(handles))
		if err != nil {
			return nil, fmt.Errorf("find objects: %w", err)
		}
		if len(batch) == 0 {
			break
		}
		handles = append(handles, batch...)
	}
	return handles, nil
}

// missingPublicKey reports whether the token holds the private key selected
// but no public-key object for it.
func missingPublicKey(pool *pkcs11pool.Pool, sel pkcs11pool.KeySelector) bool {
	sess, err := pool.Acquire(context.Background())
	if err != nil {
		return false
	}
	defer pool.Release(sess)
	if _, err := pool.FindPrivateKey(sess, sel); err != nil {
		return false
	}
	_, err = pool.FindPublicKey(sess, sel)
	return err != nil
}

// Chain returns the signing certificate, leaf first: from certFile when set
// (with the rest of its chain), otherwise from the token by certLabel and the
// key's ID. Either way the certificate must certify the key that signs.
func (k *Key) Chain(certFile, certLabel string) ([]*x509.Certificate, error) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	if k.pool == nil {
		return nil, ErrClosed
	}
	pub := k.pub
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
func (k *Key) Public() crypto.PublicKey { return k.pub }

// Sign signs digest with the token key.
func (k *Key) Sign(rand io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	if k.pool == nil {
		return nil, ErrClosed
	}
	return k.signer.Sign(rand, digest, opts)
}

// Close releases the token sessions, and the module when no other open key
// uses it, once signatures in progress have finished. Closing twice is
// harmless.
func (k *Key) Close() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.pool == nil {
		return nil
	}
	err := k.pool.Close()
	k.pool = nil
	releaseModule(k.module)
	return err
}
