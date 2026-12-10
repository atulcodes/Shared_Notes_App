// Package mail sends transactional email (e.g. password resets).
//
// Callers depend only on the Sender interface; main picks the
// implementation: SMTPSender in production (e.g. Amazon SES SMTP), or
// LogSender when no SMTP server is configured (development).
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	netmail "net/mail"
	"strings"
	"time"
)

// Message is a plain-text email.
type Message struct {
	To      string // bare address, e.g. ada@example.com
	Subject string
	Text    string
}

// Sender delivers a message or returns an error.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

var errHeaderInjection = errors.New("mail: header value contains a line break")

// build renders m as an RFC 5322 message with a quoted-printable UTF-8 body.
func build(from string, m Message, now time.Time) ([]byte, error) {
	for _, v := range []string{from, m.To, m.Subject} {
		if strings.ContainsAny(v, "\r\n") {
			return nil, errHeaderInjection
		}
	}
	fromAddr, err := netmail.ParseAddress(from)
	if err != nil {
		return nil, fmt.Errorf("mail: bad from address: %w", err)
	}
	id := make([]byte, 12)
	rand.Read(id)
	domain := fromAddr.Address[strings.LastIndex(fromAddr.Address, "@")+1:]

	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\n", fromAddr.String())
	fmt.Fprintf(&b, "To: %s\r\n", (&netmail.Address{Address: m.To}).String())
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", m.Subject))
	fmt.Fprintf(&b, "Date: %s\r\n", now.Format(time.RFC1123Z))
	fmt.Fprintf(&b, "Message-ID: <%s@%s>\r\n", hex.EncodeToString(id), domain)
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
	qp := quotedprintable.NewWriter(&b)
	qp.Write([]byte(strings.ReplaceAll(m.Text, "\n", "\r\n")))
	qp.Close()
	return b.Bytes(), nil
}

// LogSender logs messages instead of sending them. Only for development:
// a Warn line records that an email was dropped, and the recipient and body
// (which contain sign-in links) are logged only at Debug level, so they
// never reach production logs at the default level.
type LogSender struct {
	Log *slog.Logger
}

func (l LogSender) Send(ctx context.Context, m Message) error {
	l.Log.WarnContext(ctx, "email not sent (SMTP not configured)", "subject", m.Subject)
	l.Log.DebugContext(ctx, "unsent email", "to", m.To, "text", m.Text)
	return nil
}
