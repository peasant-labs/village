package main

import (
	"context"
	"errors"
	"net"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"
)

// withoutConnectionText returns err with the text of a failed database
// connection replaced by its kind. That text quotes DATABASE_URL: the user, the
// host and the database, and with a password that is not escaped also a part of
// the password. The cause stays available to errors.Is and errors.As.
func withoutConnectionText(err error) error {
	var connectErr *pgconn.ConnectError
	if !errors.As(err, &connectErr) {
		return err
	}
	kind := "the connection to the database of DATABASE_URL failed: " + connectionFailure(connectErr)
	text, quoted := err.Error(), connectErr.Error()
	if !strings.Contains(text, quoted) {
		return connectionError{text: kind, cause: err}
	}
	return connectionError{text: strings.ReplaceAll(text, quoted, kind), cause: err}
}

type connectionError struct {
	text  string
	cause error
}

func (e connectionError) Error() string { return e.text }
func (e connectionError) Unwrap() error { return e.cause }

func connectionFailure(err error) string {
	var pgErr *pgconn.PgError
	var dnsErr *net.DNSError
	var netErr net.Error
	switch {
	case errors.As(err, &pgErr):
		return "PostgreSQL refused it with SQLSTATE " + pgErr.Code
	case errors.As(err, &dnsErr):
		return "the host name did not resolve"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "the host refused it"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "nothing answered in time"
	default:
		return "check the address, the TLS settings and that the server runs"
	}
}
