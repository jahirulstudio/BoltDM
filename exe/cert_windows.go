//go:build windows

package main

import (
	"crypto/sha1"
	_ "embed"
	"log"
	"syscall"
	"unsafe"
)

// BoltDM's signing certificate (public part only). Embedding it lets
// the app offer one-click trust: after the certificate sits in the
// user's Root and Trusted Publisher stores, Windows stops warning
// about BoltDM updates. The first run of an untrusted build still
// shows SmartScreen once; trust can only be installed after launch.

//go:embed assets/boltdm-certificate.cer
var boltDMCertDER []byte

var (
	crypt32DLL                           = syscall.NewLazyDLL("crypt32.dll")
	procCertOpenStore                    = crypt32DLL.NewProc("CertOpenStore")
	procCertCloseStore                   = crypt32DLL.NewProc("CertCloseStore")
	procCertFindCertificateInStore       = crypt32DLL.NewProc("CertFindCertificateInStore")
	procCertAddEncodedCertificateToStore = crypt32DLL.NewProc("CertAddEncodedCertificateToStore")
	procCertFreeCertificateContext       = crypt32DLL.NewProc("CertFreeCertificateContext")
)

const (
	certStoreProvSystemW       = 10
	certSystemStoreCurrentUser = 1 << 16
	certFindSHA1Hash           = 1 << 16
	certEncodingX509PKCS7      = 0x00010001
	certStoreAddReplace        = 3
)

type cryptHashBlob struct {
	cbData uint32
	pbData *byte
}

func certThumbprint() [20]byte {
	return sha1.Sum(boltDMCertDER)
}

func openUserStore(name string) uintptr {
	n, _ := syscall.UTF16PtrFromString(name)
	h, _, _ := procCertOpenStore.Call(certStoreProvSystemW, 0, 0, certSystemStoreCurrentUser, uintptr(unsafe.Pointer(n)))
	return h
}

func certInStore(store uintptr) bool {
	sum := certThumbprint()
	blob := cryptHashBlob{cbData: 20, pbData: &sum[0]}
	ctx, _, _ := procCertFindCertificateInStore.Call(store, certEncodingX509PKCS7, 0, certFindSHA1Hash, uintptr(unsafe.Pointer(&blob)), 0)
	if ctx == 0 {
		return false
	}
	procCertFreeCertificateContext.Call(ctx)
	return true
}

func addCertToStore(store uintptr) bool {
	if len(boltDMCertDER) == 0 {
		return false
	}
	r, _, _ := procCertAddEncodedCertificateToStore.Call(store, certEncodingX509PKCS7, uintptr(unsafe.Pointer(&boltDMCertDER[0])), uintptr(len(boltDMCertDER)), certStoreAddReplace, 0)
	return r != 0
}

// trustCertificate installs the BoltDM certificate into the current
// user's Root and Trusted Publisher stores. Adding to Root makes
// Windows show its own one-time confirmation; a refusal is remembered
// so startup does not nag. force (tray menu) retries regardless.
func trustCertificate(force bool) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("certificate trust recovered from panic: %v", r)
		}
	}()
	root := openUserStore("Root")
	pub := openUserStore("TrustedPublisher")
	if root == 0 || pub == 0 {
		log.Printf("certificate trust: could not open certificate stores")
		return
	}
	defer procCertCloseStore.Call(root, 0)
	defer procCertCloseStore.Call(pub, 0)

	if certInStore(root) && certInStore(pub) {
		log.Printf("certificate trust: BoltDM certificate already trusted")
		return
	}
	if !force && getSettings().CertTrustDeclined {
		return
	}
	okRoot := certInStore(root) || addCertToStore(root)
	okPub := certInStore(pub) || addCertToStore(pub)
	mu.Lock()
	if okRoot && okPub {
		cfg.CertTrustDeclined = false
		log.Printf("certificate trust: BoltDM certificate installed")
	} else {
		cfg.CertTrustDeclined = true
		log.Printf("certificate trust: not installed (root=%v publisher=%v); will not ask again until tray menu is used", okRoot, okPub)
	}
	mu.Unlock()
	saveSettings()
}
