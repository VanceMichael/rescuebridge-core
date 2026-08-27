package idempotency

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

type Scope struct {
	ActorID int64
	Method  string
	Path    string
	Key     string
}

func (s Scope) Validate() error {
	if s.ActorID <= 0 || strings.TrimSpace(s.Method) == "" || !strings.HasPrefix(s.Path, "/") {
		return fmt.Errorf("invalid idempotency scope")
	}
	if len(s.Key) < 8 || len(s.Key) > 128 {
		return fmt.Errorf("idempotency key must contain 8 to 128 bytes")
	}
	return nil
}

func (s Scope) Hash() string {
	canonical := fmt.Sprintf("%d\x00%s\x00%s\x00%s", s.ActorID, strings.ToUpper(s.Method), s.Path, s.Key)
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

func RequestHash(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
