package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
)

// Error classes. An empty class means the probe was up.
const (
	ClassDNS        = "dns"
	ClassConnect    = "connect"
	ClassTLS        = "tls"
	ClassTimeout    = "timeout"
	ClassHTTPStatus = "http-status"
	ClassProxyAuth  = "proxy-auth-407"
	ClassOther      = "other"
)

// Go's transport reports a non-200 answer to CONNECT as an error whose text
// is the proxy's status text.
const proxyAuthText = "Proxy Authentication Required"

// Classify maps a probe outcome to an error class and a short message.
// err is the transport/body error (nil on a response), status the HTTP
// status (0 if none), viaProxy whether a proxy was used.
func Classify(err error, status int, viaProxy bool) (class, msg string) {
	if err == nil {
		switch {
		case status >= 200 && status < 300:
			return "", ""
		case status == http.StatusProxyAuthRequired:
			return ClassProxyAuth, "proxy requires authentication (407); Windows (NTLM/Kerberos) proxy login is not supported"
		default:
			return ClassHTTPStatus, fmt.Sprintf("HTTP %d %s", status, http.StatusText(status))
		}
	}

	msg = err.Error()
	if strings.Contains(msg, proxyAuthText) {
		return ClassProxyAuth, "proxy requires authentication (407 on CONNECT); Windows (NTLM/Kerberos) proxy login is not supported"
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return ClassDNS, msg
	}

	var (
		unknownCA x509.UnknownAuthorityError
		hostErr   x509.HostnameError
		invalid   x509.CertificateInvalidError
		verifyErr *tls.CertificateVerificationError
		recErr    tls.RecordHeaderError
		alertErr  tls.AlertError
	)
	if errors.As(err, &unknownCA) || errors.As(err, &hostErr) || errors.As(err, &invalid) ||
		errors.As(err, &verifyErr) || errors.As(err, &recErr) || errors.As(err, &alertErr) {
		return ClassTLS, msg
	}

	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return ClassTimeout, msg
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return ClassTimeout, msg
	}

	if strings.Contains(msg, "tls: ") {
		return ClassTLS, msg
	}

	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return ClassConnect, msg
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) ||
		strings.Contains(msg, "proxyconnect") {
		return ClassConnect, msg
	}
	return ClassOther, msg
}
