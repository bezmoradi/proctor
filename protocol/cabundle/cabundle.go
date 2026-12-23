package cabundle

import (
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const maxBytes = 1 << 20

func Load(path string) (*x509.CertPool, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("must be an absolute path")
	}
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return nil, errors.New("can't be read")
	case !info.Mode().IsRegular():
		return nil, errors.New("isn't a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("can't be read")
	}
	defer f.Close()
	pem, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	switch {
	case err != nil:
		return nil, errors.New("can't be read")
	case len(pem) > maxBytes:
		return nil, fmt.Errorf("is larger than %d bytes", maxBytes)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("holds no PEM certificate")
	}
	return pool, nil
}
