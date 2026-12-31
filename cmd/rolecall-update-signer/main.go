// Command rolecall-update-signer signs a release's checksums.txt, or checks that signature as
// the app does. Only the release workflow and the Owner run it; it is not part of a release.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/lukebrown14-code/rolecall/internal/releasesig"
)

const (
	keyVariable = "ROLECALL_UPDATE_SIGNING_KEY"
	usage       = "usage: rolecall-update-signer sign|verify TAG CHECKSUMS SIGNATURE"
	argCount    = 4
	sigMode     = 0o644 // the signature is published
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "rolecall-update-signer:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != argCount || args[1] == "" {
		return errors.New(usage)
	}
	action, tag, sumsPath, sigPath := args[0], args[1], args[2], args[3]
	if action != "sign" && action != "verify" {
		return errors.New(usage)
	}
	sums, err := os.ReadFile(sumsPath)
	if err != nil {
		return err
	}
	if len(sums) == 0 {
		return fmt.Errorf("%s is empty", sumsPath)
	}
	if action == "sign" {
		key := os.Getenv(keyVariable)
		if key == "" {
			return errors.New(keyVariable + " is not set")
		}
		sig, err := releasesig.Sign(key, tag, sums)
		if err != nil {
			return err
		}
		return os.WriteFile(sigPath, sig, sigMode)
	}
	sig, err := os.ReadFile(sigPath)
	if err != nil {
		return err
	}
	if !releasesig.HasKey(releasesig.PublicKeys[:]) {
		return errors.New("internal/releasesig has no public key, so every copy of Rolecall would refuse this release")
	}
	if !releasesig.Verify(releasesig.PublicKeys[:], tag, sums, sig) {
		return fmt.Errorf("the signature is not a trusted one for %s and these checksums", tag)
	}
	return nil
}
