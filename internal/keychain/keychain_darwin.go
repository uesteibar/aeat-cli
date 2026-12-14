package keychain

/*
#cgo CFLAGS: -Wno-deprecated-declarations
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <dlfcn.h>
#include <stdlib.h>
#include <string.h>

// SecKeychainChangePassword is not in the public headers; security
// set-keychain-password calls it. It is looked up at run time.
typedef OSStatus (*changePasswordFn)(SecKeychainRef, UInt32, const void *, UInt32, const void *);

static OSStatus kcNoInteraction(void) { return SecKeychainSetUserInteractionAllowed(FALSE); }

static OSStatus kcCreate(const char *path, const void *pw, UInt32 n, SecKeychainRef *kc) {
	return SecKeychainCreate(path, n, pw, FALSE, NULL, kc);
}

static OSStatus kcAutoLock(SecKeychainRef kc, UInt32 seconds) {
	SecKeychainSettings s;
	memset(&s, 0, sizeof(s));
	s.version = SEC_KEYCHAIN_SETTINGS_VERS1;
	s.lockOnSleep = TRUE;
	s.useLockInterval = TRUE;
	s.lockInterval = seconds;
	return SecKeychainSetSettings(kc, &s);
}

static OSStatus kcOpen(const char *path, SecKeychainRef *kc) { return SecKeychainOpen(path, kc); }
static OSStatus kcUnlock(SecKeychainRef kc, const void *pw, UInt32 n) { return SecKeychainUnlock(kc, n, pw, TRUE); }
static OSStatus kcLock(SecKeychainRef kc) { return SecKeychainLock(kc); }

static OSStatus kcChangePassword(SecKeychainRef kc, const void *old, UInt32 on, const void *nw, UInt32 nn) {
	changePasswordFn fn = (changePasswordFn)dlsym(RTLD_DEFAULT, "SecKeychainChangePassword");
	if (!fn) return errSecUnimplemented;
	return fn(kc, on, old, nn, nw);
}

// apps makes the trusted applications of paths.
static OSStatus apps(char **paths, int n, CFArrayRef *out) {
	CFMutableArrayRef a = CFArrayCreateMutable(NULL, n, &kCFTypeArrayCallBacks);
	for (int i = 0; i < n; i++) {
		SecTrustedApplicationRef app = NULL;
		OSStatus st = SecTrustedApplicationCreateFromPath(paths[i], &app);
		if (st) { CFRelease(a); return st; }
		CFArrayAppendValue(a, app);
		CFRelease(app);
	}
	*out = a;
	return 0;
}

static int has(CFArrayRef auths, CFStringRef auth) {
	return auths && CFArrayContainsValue(auths, CFRangeMake(0, CFArrayGetCount(auths)), auth);
}

// setApps gives the list list to every entry of access that signs or
// changes the access list (not the partition entry). With explicitOnly,
// only to the entries that already name applications; at import the
// change_acl entry gets it whatever it had, or nothing could change the
// list later.
static OSStatus setApps(SecAccessRef access, CFArrayRef list, int explicitOnly) {
	CFArrayRef acls = NULL;
	OSStatus st = SecAccessCopyACLList(access, &acls);
	if (st) return st;
	for (CFIndex i = 0; st == 0 && i < CFArrayGetCount(acls); i++) {
		SecACLRef acl = (SecACLRef)CFArrayGetValueAtIndex(acls, i);
		CFArrayRef cur = NULL; CFStringRef desc = NULL; SecKeychainPromptSelector sel = 0;
		st = SecACLCopyContents(acl, &cur, &desc, &sel);
		if (st) break;
		CFArrayRef auths = SecACLCopyAuthorizations(acl);
		if ((cur || !explicitOnly) && !has(auths, kSecACLAuthorizationPartitionID) &&
		    (has(auths, kSecACLAuthorizationSign) || has(auths, kSecACLAuthorizationChangeACL))) {
			st = SecACLSetContents(acl, list, desc, sel);
		}
		if (cur) CFRelease(cur);
		if (desc) CFRelease(desc);
		if (auths) CFRelease(auths);
	}
	CFRelease(acls);
	return st;
}

// importKey imports a PEM RSA private key, permanent and sensitive and
// not extractable, for signatures only, which only the applications of
// paths may use or change the access list of.
static OSStatus importKey(SecKeychainRef kc, const void *pem, int n, char **paths, int np) {
	CFArrayRef list = NULL;
	OSStatus st = apps(paths, np, &list);
	if (st) return st;
	SecAccessRef access = NULL;
	st = SecAccessCreate(CFSTR("aeat"), list, &access);
	if (st == 0) st = setApps(access, list, 0);
	if (st == 0) {
		SecKeyImportExportParameters kp;
		memset(&kp, 0, sizeof(kp));
		kp.version = SEC_KEY_IMPORT_EXPORT_PARAMS_VERSION;
		kp.accessRef = access;
		kp.keyAttributes = CSSM_KEYATTR_PERMANENT | CSSM_KEYATTR_SENSITIVE;
		kp.keyUsage = CSSM_KEYUSE_SIGN;
		SecExternalFormat f = kSecFormatOpenSSL;
		SecExternalItemType t = kSecItemTypePrivateKey;
		CFDataRef data = CFDataCreate(NULL, pem, n);
		CFArrayRef items = NULL;
		st = SecKeychainItemImport(data, CFSTR("key.pem"), &f, &t, kSecItemPemArmour, &kp, kc, &items);
		if (items) CFRelease(items);
		CFRelease(data);
	}
	if (access) CFRelease(access);
	CFRelease(list);
	return st;
}

static OSStatus addCertificate(SecKeychainRef kc, const void *der, int n) {
	CFDataRef data = CFDataCreate(NULL, der, n);
	SecCertificateRef cert = SecCertificateCreateWithData(NULL, data);
	CFRelease(data);
	if (!cert) return errSecDecode;
	OSStatus st = SecCertificateAddToKeychain(cert, kc);
	CFRelease(cert);
	return st;
}

static OSStatus findIdentity(SecKeychainRef kc, SecKeyRef *key, CFDataRef *der) {
	CFArrayRef list = CFArrayCreate(NULL, (const void **)&kc, 1, &kCFTypeArrayCallBacks);
	const void *keys[] = {kSecClass, kSecMatchSearchList, kSecReturnRef, kSecMatchLimit};
	const void *vals[] = {kSecClassIdentity, list, kCFBooleanTrue, kSecMatchLimitOne};
	CFDictionaryRef q = CFDictionaryCreate(NULL, keys, vals, 4, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFTypeRef res = NULL;
	OSStatus st = SecItemCopyMatching(q, &res);
	CFRelease(q);
	CFRelease(list);
	if (st) return st;
	SecIdentityRef id = (SecIdentityRef)res;
	st = SecIdentityCopyPrivateKey(id, key);
	if (st == 0) {
		SecCertificateRef c = NULL;
		st = SecIdentityCopyCertificate(id, &c);
		if (st == 0) { *der = SecCertificateCopyData(c); CFRelease(c); }
	}
	CFRelease(id);
	return st;
}

static OSStatus setAccessApps(SecKeyRef key, char **paths, int np) {
	SecKeychainItemRef item = (SecKeychainItemRef)key;
	SecAccessRef access = NULL;
	OSStatus st = SecKeychainItemCopyAccess(item, &access);
	if (st) return st;
	CFArrayRef list = NULL;
	st = apps(paths, np, &list);
	if (st == 0) st = setApps(access, list, 1);
	if (st == 0) st = SecKeychainItemSetAccess(item, access);
	if (list) CFRelease(list);
	CFRelease(access);
	return st;
}

// signApps lists the labels (the paths when they were added) of the
// applications that may sign with key; *any is 1 when any may.
static OSStatus signApps(SecKeyRef key, CFMutableArrayRef labels, int *any) {
	SecAccessRef access = NULL;
	OSStatus st = SecKeychainItemCopyAccess((SecKeychainItemRef)key, &access);
	if (st) return st;
	CFArrayRef acls = SecAccessCopyMatchingACLList(access, kSecACLAuthorizationSign);
	*any = 0;
	for (CFIndex i = 0; acls && i < CFArrayGetCount(acls); i++) {
		CFArrayRef list = NULL; CFStringRef desc = NULL; SecKeychainPromptSelector sel = 0;
		if (SecACLCopyContents((SecACLRef)CFArrayGetValueAtIndex(acls, i), &list, &desc, &sel)) continue;
		if (!list) *any = 1;
		for (CFIndex j = 0; list && j < CFArrayGetCount(list); j++) {
			CFDataRef d = NULL;
			if (SecTrustedApplicationCopyData((SecTrustedApplicationRef)CFArrayGetValueAtIndex(list, j), &d) == 0 && d) {
				CFArrayAppendValue(labels, d);
				CFRelease(d);
			}
		}
		if (list) CFRelease(list);
		if (desc) CFRelease(desc);
	}
	if (acls) CFRelease(acls);
	CFRelease(access);
	return 0;
}

// sign: alg 0 PKCS #1 v1.5, 1 PSS; hash 0 SHA-256, 1 SHA-384, 2 SHA-512.
static CFDataRef sign(SecKeyRef key, int alg, int hash, const void *d, int n, long *code) {
	SecKeyAlgorithm algs[2][3] = {
		{kSecKeyAlgorithmRSASignatureDigestPKCS1v15SHA256, kSecKeyAlgorithmRSASignatureDigestPKCS1v15SHA384, kSecKeyAlgorithmRSASignatureDigestPKCS1v15SHA512},
		{kSecKeyAlgorithmRSASignatureDigestPSSSHA256, kSecKeyAlgorithmRSASignatureDigestPSSSHA384, kSecKeyAlgorithmRSASignatureDigestPSSSHA512},
	};
	CFDataRef data = CFDataCreate(NULL, d, n);
	CFErrorRef err = NULL;
	CFDataRef sig = SecKeyCreateSignature(key, algs[alg][hash], data, &err);
	CFRelease(data);
	if (!sig) { *code = err ? CFErrorGetCode(err) : 0; if (err) CFRelease(err); }
	return sig;
}

static const UInt8 *dataPtr(CFDataRef d) { return CFDataGetBytePtr(d); }
static long dataLen(CFDataRef d) { return (long)CFDataGetLength(d); }
static CFMutableArrayRef newArray(void) { return CFArrayCreateMutable(NULL, 0, &kCFTypeArrayCallBacks); }
static long arrayLen(CFArrayRef a) { return (long)CFArrayGetCount(a); }
static CFDataRef arrayData(CFArrayRef a, long i) { return (CFDataRef)CFArrayGetValueAtIndex(a, i); }
static void release(CFTypeRef r) { if (r) CFRelease(r); }
static char *statusText(OSStatus st) {
	CFStringRef s = SecCopyErrorMessageString(st, NULL);
	if (!s) return NULL;
	CFIndex n = CFStringGetMaximumSizeForEncoding(CFStringGetLength(s), kCFStringEncodingUTF8) + 1;
	char *out = malloc(n);
	if (!CFStringGetCString(s, out, n, kCFStringEncodingUTF8)) out[0] = 0;
	CFRelease(s);
	return out;
}
*/
import "C"

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"unsafe"
)

// errSecAuthFailed is what the keychain answers to a wrong password, and
// to a signature by a binary that its access list does not name.
const errSecAuthFailed = -25293

func init() {
	// A daemon must never wait on a dialog: every refusal comes back as an
	// error.
	C.kcNoInteraction()
}

func status(op string, st C.OSStatus) error {
	if st == 0 {
		return nil
	}
	text := ""
	if c := C.statusText(st); c != nil {
		text = C.GoString(c)
		C.free(unsafe.Pointer(c))
	}
	return fmt.Errorf("keychain: %s: OSStatus %d (%s)", op, int(st), text)
}

func cbytes(b []byte) (unsafe.Pointer, func()) {
	p := C.CBytes(b)
	return p, func() {
		C.memset(p, 0, C.size_t(len(b)))
		C.free(p)
	}
}

func cpaths(paths []string) (**C.char, func()) {
	arr := C.malloc(C.size_t(len(paths)) * C.size_t(unsafe.Sizeof(uintptr(0))))
	list := unsafe.Slice((**C.char)(arr), len(paths))
	for i, p := range paths {
		list[i] = C.CString(p)
	}
	return (**C.char)(arr), func() {
		for _, c := range list {
			C.free(unsafe.Pointer(c))
		}
		C.free(arr)
	}
}

func goData(d C.CFDataRef) []byte {
	return C.GoBytes(unsafe.Pointer(C.dataPtr(d)), C.int(C.dataLen(d)))
}

// Keychain is an open file keychain.
type Keychain struct{ ref C.SecKeychainRef }

// Create makes the keychain at path with password. It locks by itself
// after a minute without use and on sleep.
func Create(path string, password []byte) (*Keychain, error) {
	cp := C.CString(path)
	defer C.free(unsafe.Pointer(cp))
	pw, done := cbytes(password)
	defer done()
	var kc C.SecKeychainRef
	if err := status("create", C.kcCreate(cp, pw, C.UInt32(len(password)), &kc)); err != nil {
		if kc != 0 {
			C.release(C.CFTypeRef(kc))
		}
		return nil, err
	}
	k := &Keychain{kc}
	if err := k.autoLock(); err != nil {
		k.Close()
		return nil, err
	}
	return k, nil
}

// Open opens the keychain at path, which must exist: SecKeychainOpen
// itself accepts a missing file.
func Open(path string) (*Keychain, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("keychain: %w", err)
	}
	cp := C.CString(path)
	defer C.free(unsafe.Pointer(cp))
	var kc C.SecKeychainRef
	if err := status("open", C.kcOpen(cp, &kc)); err != nil {
		return nil, err
	}
	return &Keychain{kc}, nil
}

// Close releases k.
func (k *Keychain) Close() {
	if k.ref != 0 {
		C.release(C.CFTypeRef(k.ref))
		k.ref = 0
	}
}

// Unlock unlocks k with password; a wrong one is ErrWrongPassword.
func (k *Keychain) Unlock(password []byte) error {
	pw, done := cbytes(password)
	defer done()
	st := C.kcUnlock(k.ref, pw, C.UInt32(len(password)))
	if st == errSecAuthFailed {
		return ErrWrongPassword
	}
	return status("unlock", st)
}

// Lock locks k.
func (k *Keychain) Lock() error { return status("lock", C.kcLock(k.ref)) }

// autoLockSeconds: macOS locks an unlocked keychain after this long
// without use, and on sleep.
const autoLockSeconds = 60

// autoLock makes macOS lock the unlocked k by itself. A human broker locks
// it after each call; this covers a broker that dies before it does. An
// agent broker unlocks it again when it finds it locked.
func (k *Keychain) autoLock() error {
	return status("set auto-lock", C.kcAutoLock(k.ref, C.UInt32(autoLockSeconds)))
}

// ChangePassword changes the password of k from old to new.
func (k *Keychain) ChangePassword(old, new []byte) error {
	o, doneOld := cbytes(old)
	defer doneOld()
	n, doneNew := cbytes(new)
	defer doneNew()
	st := C.kcChangePassword(k.ref, o, C.UInt32(len(old)), n, C.UInt32(len(new)))
	if st == errSecAuthFailed {
		return ErrWrongPassword
	}
	return status("change password", st)
}

// ImportKey imports the RSA key of pemKey (PKCS #1), not extractable.
// Only the binaries at apps may sign with it or change its access list.
func (k *Keychain) ImportKey(pemKey []byte, apps []string) error {
	p, done := cbytes(pemKey)
	defer done()
	cp, free := cpaths(apps)
	defer free()
	return status("import key", C.importKey(k.ref, p, C.int(len(pemKey)), cp, C.int(len(apps))))
}

// AddCertificate adds the certificate of der, which makes the identity
// with the key.
func (k *Keychain) AddCertificate(der []byte) error {
	p, done := cbytes(der)
	defer done()
	return status("add certificate", C.addCertificate(k.ref, p, C.int(len(der))))
}

// identity is the key of the keychain and its certificate.
type identity struct {
	key  C.SecKeyRef
	cert *x509.Certificate
}

func (k *Keychain) identity() (*identity, error) {
	var key C.SecKeyRef
	var der C.CFDataRef
	if err := status("find the identity", C.findIdentity(k.ref, &key, &der)); err != nil {
		return nil, err
	}
	b := goData(der)
	C.release(C.CFTypeRef(der))
	cert, err := x509.ParseCertificate(b)
	if err != nil {
		C.release(C.CFTypeRef(key))
		return nil, fmt.Errorf("keychain: certificate: %w", err)
	}
	if _, ok := cert.PublicKey.(*rsa.PublicKey); !ok {
		C.release(C.CFTypeRef(key))
		return nil, errors.New("keychain: the key is not RSA")
	}
	return &identity{key: key, cert: cert}, nil
}

func (id *identity) close() {
	if id.key != 0 {
		C.release(C.CFTypeRef(id.key))
		id.key = 0
	}
}

func (id *identity) Public() crypto.PublicKey { return id.cert.PublicKey }

var hashIndex = map[crypto.Hash]int{crypto.SHA256: 0, crypto.SHA384: 1, crypto.SHA512: 2}

// Sign signs digest with PKCS #1 v1.5, or PSS with a salt as long as the
// hash. A refusal of the access list is ErrNotAuthorized.
func (id *identity) Sign(_ io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	h, ok := hashIndex[opts.HashFunc()]
	if !ok || len(digest) != opts.HashFunc().Size() {
		return nil, fmt.Errorf("keychain: unsupported hash %v", opts.HashFunc())
	}
	alg := 0
	if po, pss := opts.(*rsa.PSSOptions); pss {
		if po.SaltLength != rsa.PSSSaltLengthEqualsHash && po.SaltLength != opts.HashFunc().Size() {
			return nil, fmt.Errorf("keychain: unsupported PSS salt length %d", po.SaltLength)
		}
		alg = 1
	}
	var code C.long
	sig := C.sign(id.key, C.int(alg), C.int(h), unsafe.Pointer(&digest[0]), C.int(len(digest)), &code)
	if sig == 0 {
		if code == errSecAuthFailed {
			return nil, ErrNotAuthorized
		}
		return nil, fmt.Errorf("keychain: sign: error %d", int(code))
	}
	defer C.release(C.CFTypeRef(sig))
	return goData(sig), nil
}

// Allow makes the binaries at apps the only ones that may sign with the
// key and change its access list. Only a binary that the list names now
// may change it.
func (k *Keychain) Allow(apps []string) error {
	id, err := k.identity()
	if err != nil {
		return err
	}
	defer id.close()
	cp, free := cpaths(apps)
	defer free()
	st := C.setAccessApps(id.key, cp, C.int(len(apps)))
	if st == errSecAuthFailed {
		return ErrNotAuthorized
	}
	return status("set the access list", st)
}

// anyApp stands for an entry of the access list that lets any binary sign.
const anyApp = "*"

// Apps lists the binaries that may sign, by the path each had when it was
// added.
func (k *Keychain) Apps() ([]string, error) {
	id, err := k.identity()
	if err != nil {
		return nil, err
	}
	defer id.close()
	labels := C.newArray()
	defer C.release(C.CFTypeRef(labels))
	var anyApps C.int
	if err := status("read the access list", C.signApps(id.key, labels, &anyApps)); err != nil {
		return nil, err
	}
	var out []string
	if anyApps != 0 {
		out = append(out, anyApp)
	}
	for i := C.long(0); i < C.arrayLen(C.CFArrayRef(labels)); i++ {
		out = append(out, string(bytes.TrimRight(goData(C.arrayData(C.CFArrayRef(labels), i)), "\x00")))
	}
	return out, nil
}

// Signer signs with the key of the keychain of a state directory. An
// agent broker unlocks the keychain once with its password file. A human
// broker keeps it locked and unlocks it for each signature with the
// password of the call, then locks it again.
type Signer struct {
	s    *shared
	auth []byte // the password of a call of a human broker
}

type shared struct {
	mu    sync.Mutex // one unlock, signature and lock at a time
	kc    *Keychain
	id    *identity
	agent []byte // the password of an agent broker; nil for a human one
	salt  []byte // the salt of a human broker
}

// OpenSigner opens the keychain of the state directory dir.
func OpenSigner(dir string, human bool) (*Signer, error) {
	kc, err := Open(Path(dir))
	if err != nil {
		return nil, err
	}
	// macOS keeps a keychain unlocked in a session after the process that
	// unlocked it ends, with the key it had then. After another session
	// changed the password, that state refuses the new one, and the old one
	// too once it is put back. Locked, the next unlock reads the file.
	if err := kc.Lock(); err != nil {
		kc.Close()
		return nil, err
	}
	sh := &shared{kc: kc}
	if human {
		if sh.salt, err = os.ReadFile(filepath.Join(dir, SaltFile)); err != nil {
			kc.Close()
			return nil, fmt.Errorf("keychain: salt: %w", err)
		}
		sh.salt = bytes.TrimSpace(sh.salt)
	} else {
		if sh.agent, err = ReadPassword(dir); err == nil {
			err = kc.Unlock(sh.agent)
		}
		if err != nil {
			kc.Close()
			return nil, err
		}
	}
	// The identity is there while the keychain is locked: the key
	// reference is only used under the lock.
	if sh.id, err = kc.identity(); err != nil {
		kc.Close()
		return nil, err
	}
	// An agent broker signs once now, so that a binary that the access
	// list does not name stops at start, with ErrNotAuthorized.
	if !human {
		if err := check(kc); err != nil {
			sh.id.close()
			kc.Close()
			return nil, err
		}
	}
	return &Signer{s: sh}, nil
}

func (s *Signer) Public() crypto.PublicKey { return s.s.id.Public() }

// Sign signs digest. An agent broker that finds the keychain locked
// unlocks it once and signs again.
func (s *Signer) Sign(rand io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	sh := s.s
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.agent != nil {
		sig, err := sh.id.Sign(rand, digest, opts)
		// Another process may have locked the keychain since: a locked
		// one fails in more ways than one, so any failure unlocks once.
		if err != nil && sh.kc.Unlock(sh.agent) == nil {
			sig, err = sh.id.Sign(rand, digest, opts)
		}
		return sig, err
	}
	if s.auth == nil {
		return nil, ErrNoAuth
	}
	if err := sh.kc.Unlock(s.auth); err != nil {
		return nil, err
	}
	defer sh.kc.Lock()
	return sh.id.Sign(rand, digest, opts)
}

// ForContext is s with the password of the call in ctx, when it has one.
func (s *Signer) ForContext(ctx context.Context) crypto.Signer {
	if a := authFrom(ctx); a != nil {
		return &Signer{s: s.s, auth: a}
	}
	return s
}

// AuthFromPassword is the keychain password of a human broker for the
// password that the person typed.
func (s *Signer) AuthFromPassword(password []byte) []byte { return PasswordFrom(password, s.s.salt) }

// WithAuth gives ctx the keychain password of one call.
func (s *Signer) WithAuth(ctx context.Context, auth []byte) context.Context {
	return WithAuth(ctx, auth)
}

// CheckAuth unlocks the keychain with auth and signs once: a wrong
// password is ErrWrongPassword, and nothing reaches the AEAT.
func (s *Signer) CheckAuth(auth []byte) error {
	sh := s.s
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if err := sh.kc.Unlock(auth); err != nil {
		return err
	}
	defer sh.kc.Lock()
	return check(sh.kc)
}
