package storage

import (
	"encoding/base64"
	"fmt"
)

// writeErr folds a write's two error channels into one.
func writeErr(what string, results []WriteResult, err error) error {
	if err != nil {
		return fmt.Errorf("storage: %s: %w", what, err)
	}
	if len(results) > 0 && results[0].Err != nil {
		return fmt.Errorf("storage: %s: %w", what, results[0].Err)
	}
	return nil
}

// writeErrAll is writeErr for multi-statement writes: it reports the first
// failing statement.
func writeErrAll(what string, results []WriteResult, err error) error {
	if err != nil {
		return fmt.Errorf("storage: %s: %w", what, err)
	}
	for _, res := range results {
		if res.Err != nil {
			return fmt.Errorf("storage: %s: %w", what, res.Err)
		}
	}
	return nil
}

func b64enc(b []byte) string {
	return base64.StdEncoding.EncodeToString(b)
}

func b64dec(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}
