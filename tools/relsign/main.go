// relsign makes the release key and signs builds of the sync program.
//
//	go run ./tools/relsign keygen <keyfile>            create the key, print the public half
//	go run ./tools/relsign pub <keyfile>               print the public half again
//	go run ./tools/relsign sign <keyfile> <version> <file>   write <file>.sig
//
// The key file is the secret: keep it on the maintainer's computer (and a backup), never
// on the server and never in a repository. Whoever has it can ship updates to every player.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"os"
	"strings"

	"github.com/azdaq/azdaq-sync/release"
)

func main() {
	if len(os.Args) < 3 {
		usage()
	}
	switch os.Args[1] {
	case "keygen":
		if _, err := os.Stat(os.Args[2]); err == nil {
			fail("the key file already exists; refusing to overwrite it: " + os.Args[2])
		}
		pub, key, err := ed25519.GenerateKey(nil)
		check(err)
		check(os.WriteFile(os.Args[2], []byte(base64.StdEncoding.EncodeToString(key.Seed())+"\n"), 0o600))
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
	case "pub":
		fmt.Println(base64.StdEncoding.EncodeToString(load(os.Args[2]).Public().(ed25519.PublicKey)))
	case "sign":
		if len(os.Args) != 5 {
			usage()
		}
		file, err := os.ReadFile(os.Args[4])
		check(err)
		check(os.WriteFile(os.Args[4]+".sig", []byte(release.Sign(load(os.Args[2]), os.Args[3], file)+"\n"), 0o644))
		fmt.Println(os.Args[4] + ".sig")
	default:
		usage()
	}
}

func load(path string) ed25519.PrivateKey {
	b, err := os.ReadFile(path)
	check(err)
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		fail("not a release key file: " + path)
	}
	return ed25519.NewKeyFromSeed(seed)
}

func usage() {
	fail("usage: relsign keygen <keyfile> | pub <keyfile> | sign <keyfile> <version> <file>")
}

func check(err error) {
	if err != nil {
		fail(err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "relsign:", msg)
	os.Exit(1)
}
