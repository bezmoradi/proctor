package simtls

import (
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
)

type Flags struct {
	Cert, Key, Names, CAOut string
}

func (f *Flags) Register(flags *flag.FlagSet, signs string) {
	flags.StringVar(&f.Cert, "cert", "", "TLS: your own PEM certificate (with --key)")
	flags.StringVar(&f.Key, "key", "", "TLS: your own PEM private key (with --cert)")
	flags.StringVar(&f.Names, "tls-name", "", "TLS: comma-separated host names and IP addresses for a certificate made at start (with --ca-out)")
	flags.StringVar(&f.CAOut, "ca-out", "", "TLS: where to write the CA certificate that signs "+signs)
}

func (f *Flags) Check() error {
	switch {
	case (f.Cert == "") != (f.Key == ""):
		return errors.New("--cert and --key go together")
	case f.Names != "" && f.CAOut == "":
		return errors.New("--tls-name needs --ca-out, the file the CA that signs its certificate is written to")
	case f.Cert != "" && f.Names != "":
		return errors.New("--cert/--key and --tls-name/--ca-out are two ways to serve TLS; give one")
	}
	return nil
}

func (f *Flags) CheckCAUsed() error {
	if f.CAOut != "" && f.Names == "" {
		return errors.New("--ca-out writes the CA for --tls-name, and there is no --tls-name")
	}
	return nil
}

func (f *Flags) On() bool { return f.Cert != "" || f.Names != "" }

func (f *Flags) Own(protocols ...string) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(f.Cert, f.Key)
	if err != nil {
		return nil, fmt.Errorf("--cert/--key: %v", err)
	}
	return ServerTLS(cert, protocols...), nil
}

func (f *Flags) Config(protocols ...string) (*tls.Config, error) {
	switch {
	case f.Cert != "":
		return f.Own(protocols...)
	case f.Names == "":
		return nil, nil
	}
	dns, ips, err := SplitNames(f.Names)
	if err != nil {
		return nil, err
	}
	ca, err := NewCA(dns, ips)
	if err != nil {
		return nil, fmt.Errorf("making the CA: %v", err)
	}
	cert, err := ca.Leaf(dns, ips)
	if err != nil {
		return nil, fmt.Errorf("making the TLS certificate: %v", err)
	}
	if err := WriteCA(f.CAOut, ca.PEM); err != nil {
		return nil, err
	}
	return ServerTLS(cert, protocols...), nil
}
