package ops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

// HashFile returns the SHA-256 of path as hex, reading in chunks so ctx can stop it.
func HashFile(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if ctx != nil && ctx.Err() != nil {
			return "", ErrCanceled
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// verifyCopy re-reads src and dst and fails when their contents differ.
func (r *runner) verifyCopy(src, dst string) error {
	a, err := HashFile(r.ctl.Ctx, src)
	if err != nil {
		return fmt.Errorf("verify %s: %w", src, err)
	}
	b, err := HashFile(r.ctl.Ctx, dst)
	if err != nil {
		return fmt.Errorf("verify %s: %w", dst, err)
	}
	if !bytes.Equal([]byte(a), []byte(b)) {
		return fmt.Errorf("verification failed: %s differs from its source %s", dst, src)
	}
	return nil
}
