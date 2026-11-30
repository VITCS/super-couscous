// Package mail sends transactional email over SMTP (standard library only).
// When no SMTP host is configured, Send is a no-op that reports false, and
// callers fall back to showing links in the UI.
package mail

import (
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"
)

// Sender sends email. Config is the SMTP implementation; tests use a recorder.
type Sender interface {
	Enabled() bool
	Send(to, subject, body string) (bool, error)
}

// Config holds SMTP settings. Host empty = email disabled.
type Config struct {
	Host     string
	Port     string
	Username string
	Password string
	From     string
}

// Enabled reports whether email can be sent.
func (c Config) Enabled() bool { return c.Host != "" && c.From != "" }

func header(s string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(s) }

// Send delivers a plain-text email. It returns (false, nil) when disabled.
func (c Config) Send(to, subject, body string) (bool, error) {
	if !c.Enabled() {
		return false, nil
	}
	port := c.Port
	if port == "" {
		port = "587"
	}
	msg := "From: " + header(c.From) + "\r\n" +
		"To: " + header(to) + "\r\n" +
		"Subject: " + header(subject) + "\r\n" +
		"Date: " + time.Now().Format(time.RFC1123Z) + "\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n" +
		strings.ReplaceAll(body, "\n", "\r\n")
	var auth smtp.Auth
	if c.Username != "" {
		auth = smtp.PlainAuth("", c.Username, c.Password, c.Host)
	}
	addr := net.JoinHostPort(c.Host, port)
	if err := smtp.SendMail(addr, auth, fromAddress(c.From), []string{to}, []byte(msg)); err != nil {
		return false, fmt.Errorf("smtp %s: %w", addr, err)
	}
	return true, nil
}

// fromAddress extracts the bare address from "Name <addr>".
func fromAddress(from string) string {
	if i := strings.LastIndex(from, "<"); i >= 0 {
		return strings.TrimSuffix(from[i+1:], ">")
	}
	return from
}
