// Package approval computes the fingerprint the owner approves before an app may run. It is pure.
package approval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// Input is what an approval covers: the app's id, the absolute cleaned path of its folder, its
// origin, the start command for this OS and its direct port (0 when proxied). A change to any of
// them needs a new approval, so a different folder with the same id and command is not approved.
type Input struct {
	ID      string   `json:"id"`
	Folder  string   `json:"folder"`
	Origin  string   `json:"origin"`
	Command []string `json:"command"`
	Port    int      `json:"port"`
}

// Fingerprint is the hex SHA-256 of the canonical JSON of in. Struct field order fixes the key
// order, and encoding/json escapes the same input the same way every time.
func Fingerprint(in Input) string {
	if in.Command == nil {
		in.Command = []string{}
	}
	b, _ := json.Marshal(in) //nolint:errchkjson // a struct of strings and ints always encodes
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Approved reports whether the stored fingerprint covers the current one.
func Approved(stored, current string) bool {
	return stored != "" && stored == current
}
