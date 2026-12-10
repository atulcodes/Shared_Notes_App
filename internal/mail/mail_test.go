package mail

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"strings"
	"testing"
	"time"
)

func TestBuildProducesParseableMessage(t *testing.T) {
	raw, err := build("Shared Notes <no-reply@example.com>", Message{
		To: "ada@example.com", Subject: "Réinitialiser", Text: "Hello\nhttps://x/#/reset?token=abc",
	}, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.Header.Get("To"); got != "<ada@example.com>" {
		t.Errorf("To = %q", got)
	}
	subject, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if subject != "Réinitialiser" {
		t.Errorf("Subject = %q", subject)
	}
	body, _ := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if !strings.Contains(string(body), "https://x/#/reset?token=abc") {
		t.Errorf("body = %q", body)
	}
}

func TestBuildRejectsHeaderInjection(t *testing.T) {
	for _, m := range []Message{
		{To: "a@example.com\r\nBcc: evil@example.com", Subject: "x"},
		{To: "a@example.com", Subject: "x\nBcc: evil@example.com"},
	} {
		if _, err := build("n@example.com", m, time.Now()); err != errHeaderInjection {
			t.Errorf("expected header injection error for %+v, got %v", m, err)
		}
	}
}

// TestSMTPSenderDeliversToServer runs SMTPSender against a minimal in-process
// SMTP server (no TLS, no auth, like Mailpit in development).
func TestSMTPSenderDeliversToServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	received := make(chan string, 1)
	go fakeSMTP(t, ln, received)

	port := ln.Addr().(*net.TCPAddr).Port
	s := &SMTPSender{Host: "127.0.0.1", Port: port, From: "Notes <no-reply@example.com>", Timeout: 5 * time.Second}
	if err := s.Send(context.Background(), Message{To: "ada@example.com", Subject: "Hi", Text: "token link"}); err != nil {
		t.Fatal(err)
	}
	select {
	case data := <-received:
		if !strings.Contains(data, "MAIL FROM:<no-reply@example.com>") || !strings.Contains(data, "RCPT TO:<ada@example.com>") ||
			!strings.Contains(data, "token link") {
			t.Fatalf("unexpected SMTP transcript:\n%s", data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server received nothing")
	}
}

func fakeSMTP(t *testing.T, ln net.Listener, out chan<- string) {
	conn, err := ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	var transcript strings.Builder
	reply := func(s string) { io.WriteString(conn, s+"\r\n") }
	reply("220 fake ESMTP")
	inData := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		transcript.WriteString(line)
		if inData {
			if line == ".\r\n" {
				inData = false
				reply("250 queued")
			}
			continue
		}
		switch cmd := strings.ToUpper(strings.SplitN(strings.TrimSpace(line), " ", 2)[0]); cmd {
		case "EHLO", "HELO":
			reply("250 fake")
		case "MAIL", "RCPT", "RSET", "NOOP":
			reply("250 ok")
		case "DATA":
			inData = true
			reply("354 go ahead")
		case "QUIT":
			reply("221 bye")
			out <- transcript.String()
			return
		default:
			reply("502 unsupported")
		}
	}
}
