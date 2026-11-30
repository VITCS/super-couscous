package main

import (
	"bufio"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Message is one captured email.
type Message struct {
	ID      int
	At      time.Time
	From    string
	To      []string
	Subject string
	Body    string
}

// Inbox is a tiny SMTP server that keeps every message in memory.
type Inbox struct {
	mu   sync.Mutex
	msgs []Message
}

// Count returns the number of messages.
func (in *Inbox) Count() int {
	in.mu.Lock()
	defer in.mu.Unlock()
	return len(in.msgs)
}

// Serve accepts SMTP connections.
func (in *Inbox) Serve(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go in.handle(c)
	}
}

func (in *Inbox) handle(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(time.Minute))
	r := bufio.NewReader(c)
	w := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
	w("220 sandbox ESMTP")
	var m Message
	var data strings.Builder
	inData := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		if inData {
			if line == ".\r\n" {
				inData = false
				m.Body, m.Subject = parseMail(data.String())
				in.mu.Lock()
				m.ID, m.At = len(in.msgs)+1, time.Now()
				in.msgs = append(in.msgs, m)
				in.mu.Unlock()
				m, data = Message{}, strings.Builder{}
				w("250 queued")
				continue
			}
			data.WriteString(strings.TrimPrefix(line, "."))
			continue
		}
		cmd := strings.TrimSpace(line)
		up := strings.ToUpper(cmd)
		switch {
		case strings.HasPrefix(up, "EHLO"), strings.HasPrefix(up, "HELO"):
			w("250 sandbox")
		case strings.HasPrefix(up, "MAIL FROM:"):
			m.From = strings.Trim(cmd[10:], "<> ")
			w("250 ok")
		case strings.HasPrefix(up, "RCPT TO:"):
			m.To = append(m.To, strings.Trim(cmd[8:], "<> "))
			w("250 ok")
		case up == "DATA":
			inData = true
			w("354 end with .")
		case up == "QUIT":
			w("221 bye")
			return
		default:
			w("250 ok")
		}
	}
}

func parseMail(raw string) (body, subject string) {
	head, b, _ := strings.Cut(raw, "\r\n\r\n")
	for _, l := range strings.Split(head, "\r\n") {
		if strings.HasPrefix(strings.ToLower(l), "subject:") {
			subject = strings.TrimSpace(l[8:])
		}
	}
	return strings.ReplaceAll(b, "\r\n", "\n"), subject
}

var urlRe = regexp.MustCompile(`https?://[^\s<>"]+`)

func (in *Inbox) page(s *Sandbox) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		in.mu.Lock()
		msgs := append([]Message(nil), in.msgs...)
		in.mu.Unlock()
		b := &strings.Builder{}
		if id, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/mail/")); err == nil && id >= 1 && id <= len(msgs) {
			m := msgs[id-1]
			linked := urlRe.ReplaceAllStringFunc(template.HTMLEscapeString(m.Body), func(u string) string {
				return `<a href="` + u + `">` + u + `</a>`
			})
			fmt.Fprintf(b, `<div class="card"><p><a href="/mail">← Inbox</a></p><h2>%s</h2><p class="muted">To %s · %s</p><pre>%s</pre></div>`,
				esc(m.Subject), esc(strings.Join(m.To, ", ")), m.At.Format("15:04:05"), linked)
			s.render(w, "Email", 0, template.HTML(b.String()))
			return
		}
		b.WriteString(`<div class="card"><table><tr><th>When</th><th>To</th><th>Subject</th></tr>`)
		for i := len(msgs) - 1; i >= 0; i-- {
			m := msgs[i]
			fmt.Fprintf(b, `<tr><td class="muted">%s</td><td>%s</td><td><a href="/mail/%d">%s</a></td></tr>`, m.At.Format("15:04:05"), esc(strings.Join(m.To, ", ")), m.ID, esc(m.Subject))
		}
		if len(msgs) == 0 {
			b.WriteString(`<tr><td colspan="3" class="muted">No email yet.</td></tr>`)
		}
		b.WriteString(`</table></div>`)
		s.render(w, "Inbox", 5, template.HTML(b.String()))
	}
}
