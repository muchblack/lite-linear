package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"github.com/muchblack/lite-linear/internal/config"
	"strings"
)

func Bearer(header string, tokens []config.Token) (string, bool) {
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	digest := sha256.Sum256([]byte(parts[1]))
	encoded := hex.EncodeToString(digest[:])
	actor := ""
	matched := false
	for _, token := range tokens {
		if subtle.ConstantTimeCompare([]byte(encoded), []byte(token.Digest)) == 1 {
			actor = "mcp:" + token.Name
			matched = true
		}
	}
	return actor, matched
}
