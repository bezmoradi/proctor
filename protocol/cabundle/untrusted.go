package cabundle

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"strings"
)

const Failed = "tls: failed to verify certificate: "

func Setting(name string) string {
	return "set " + name + " to the CA certificate that signs the server's certificate"
}

func Advice(err error, sign, address string) string {
	why, refused := reason(err)
	if !refused {
		return ""
	}
	return adviceFor(why, sign, address)
}

func AdviceFromText(text, sign, address string) string {
	_, why, refused := strings.Cut(text, Failed)
	if !refused {
		return ""
	}
	return adviceFor(why, sign, address)
}

func reason(err error) (string, bool) {
	if e, ok := errors.AsType[x509.HostnameError](err); ok {
		return e.Error(), true
	}
	if e, ok := errors.AsType[x509.CertificateInvalidError](err); ok {
		return e.Error(), true
	}
	if e, ok := errors.AsType[x509.UnknownAuthorityError](err); ok {
		return e.Error(), true
	}
	if e, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return e.Error(), true
	}
	return "", false
}

func adviceFor(why, sign, address string) string {
	says := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(why, p) {
				return true
			}
		}
		return false
	}
	switch {
	case says("relies on legacy Common Name field"):
		return "the certificate gives the server's name only as its common name, which no current program reads, so issue it with the name as a subject alternative name"
	case says("certificate is valid for", "certificate is not valid for any names", "cannot validate certificate for"):
		return "the certificate doesn't hold the host name that " + address + " gives, so name the server by one it holds"
	case says("certificate has expired", "certificate is expired"):
		return "the certificate has expired or isn't valid yet, so renew it, or correct this machine's clock"
	case says("incompatible key usage"):
		return "the certificate isn't made for a server, so issue it with serverAuth in its extended key usage"
	case says("not authorized to sign for this name", "not authorized for an extended key usage", "too many intermediates", "issuer has name constraints"):
		return "a CA certificate that signs the server's certificate doesn't allow it, so issue the certificate within that CA's limits, or from another CA"
	}
	return sign
}
