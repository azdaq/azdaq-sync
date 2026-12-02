// Package release describes a published build of the sync program and how its signature
// is made and checked.
//
// A release is signed with an Ed25519 key that never leaves the maintainer's computer.
// The public half is compiled into the program, which refuses any update whose signature
// does not match: someone who took over the download server still cannot ship code to
// players. The signature covers the version and the file's SHA-256, so an old (validly
// signed) build cannot be passed off as a newer one.
package release

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
)

// Info is what the website publishes about the current build (GET /api/sync-app).
type Info struct {
	Version string `json:"version"`
	URL     string `json:"url"` // path on the same server
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	Sig     string `json:"sig"` // base64 Ed25519 signature of Message(version, sha256)
}

// Message is the exact text that is signed.
func Message(version, sha256hex string) []byte {
	return []byte("azdaq-sync release\n" + version + "\n" + strings.ToLower(sha256hex) + "\n")
}

// Sign returns the base64 signature for a build.
func Sign(key ed25519.PrivateKey, version string, file []byte) string {
	sum := sha256.Sum256(file)
	return base64.StdEncoding.EncodeToString(ed25519.Sign(key, Message(version, hex.EncodeToString(sum[:]))))
}

// Verify checks that file is exactly the build info describes and that the maintainer
// signed it.
func Verify(pub ed25519.PublicKey, info Info, file []byte) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("this build has no release key")
	}
	sum := sha256.Sum256(file)
	got := hex.EncodeToString(sum[:])
	if !strings.EqualFold(got, info.SHA256) {
		return errors.New("checksum mismatch")
	}
	sig, err := base64.StdEncoding.DecodeString(info.Sig)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("signature missing or malformed")
	}
	if !ed25519.Verify(pub, Message(info.Version, got), sig) {
		return errors.New("signature does not match")
	}
	return nil
}

// Newer reports whether version a ("0.2.0") is after b. Versions that do not parse are
// never newer, so a malformed answer cannot trigger an update.
func Newer(a, b string) bool {
	x, ok1 := parse(a)
	y, ok2 := parse(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func parse(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 99999 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
