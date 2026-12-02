package release

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestSignAndVerify(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	other, _, _ := ed25519.GenerateKey(nil)
	file := []byte("the program")
	sum := sha256.Sum256(file)
	info := Info{Version: "0.2.0", SHA256: hex.EncodeToString(sum[:]), Sig: Sign(key, "0.2.0", file)}
	if err := Verify(pub, info, file); err != nil {
		t.Fatalf("a correct release: %v", err)
	}
	if Verify(other, info, file) == nil {
		t.Error("another key must not verify")
	}
	if Verify(pub, info, []byte("the program, changed")) == nil {
		t.Error("a changed file must not verify")
	}
	// An old build relabelled as a newer version: the signature covers the version.
	relabelled := info
	relabelled.Version = "9.9.9"
	if Verify(pub, relabelled, file) == nil {
		t.Error("a relabelled version must not verify")
	}
	unsigned := info
	unsigned.Sig = ""
	if Verify(pub, unsigned, file) == nil || Verify(nil, info, file) == nil {
		t.Error("no signature or no key must not verify")
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.2.0", "0.1.9", true}, {"0.1.10", "0.1.9", true}, {"1.0.0", "0.9.9", true},
		{"0.1.0", "0.1.0", false}, {"0.1.0", "0.2.0", false},
		{"", "0.1.0", false}, {"9", "0.1.0", false}, {"1.2.x", "0.1.0", false}, {"0.2.0", "junk", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
