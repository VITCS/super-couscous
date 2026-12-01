package api

import (
	"regexp"
	"strings"
	"sync"
	"testing"
)

// mailbox is a test mail.Sender that records messages instead of sending them.
type mailbox struct {
	mu   sync.Mutex
	msgs []sentMail
}

type sentMail struct{ To, Subject, Body string }

func (m *mailbox) Enabled() bool { return true }

func (m *mailbox) Send(to, subject, body string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.msgs = append(m.msgs, sentMail{to, subject, body})
	return true, nil
}

var linkRe = regexp.MustCompile(`https?://\S+`)

// token returns the token from the newest email to `to` whose link contains pathPrefix.
func (m *mailbox) token(t *testing.T, to, pathPrefix string) string {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.msgs) - 1; i >= 0; i-- {
		if !strings.EqualFold(m.msgs[i].To, to) {
			continue
		}
		for _, l := range linkRe.FindAllString(m.msgs[i].Body, -1) {
			if j := strings.Index(l, pathPrefix); j >= 0 {
				return l[j+len(pathPrefix):]
			}
		}
	}
	t.Fatalf("no email to %s with a %s link", to, pathPrefix)
	return ""
}

func (m *mailbox) count(to, subjectContains string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, msg := range m.msgs {
		if strings.EqualFold(msg.To, to) && strings.Contains(msg.Subject, subjectContains) {
			n++
		}
	}
	return n
}

// verifyEmail follows the emailed verification link for `email`.
func verifyEmail(t *testing.T, c *client, mb *mailbox, email string) {
	t.Helper()
	c.must(200, "POST", "/api/auth/verify-email", map[string]string{"token": mb.token(t, email, "/verify-email?token=")})
}
