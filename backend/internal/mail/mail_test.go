package mail

import (
	"bufio"
	"net"
	"strings"
	"testing"
)

// fakeSMTP accepts one message and returns what it received.
func fakeSMTP(t *testing.T) (addr string, got chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	got = make(chan string, 1)
	go func() {
		defer ln.Close()
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		w := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		w("220 fake ESMTP")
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
					w("250 queued")
					continue
				}
				data.WriteString(line)
				continue
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
				w("250 fake")
			case strings.HasPrefix(cmd, "MAIL FROM"), strings.HasPrefix(cmd, "RCPT TO"):
				data.WriteString(strings.TrimSpace(line) + "\n")
				w("250 ok")
			case cmd == "DATA":
				inData = true
				w("354 go ahead")
			case cmd == "QUIT":
				w("221 bye")
				got <- data.String()
				return
			default:
				w("250 ok")
			}
		}
	}()
	return ln.Addr().String(), got
}

func TestSend(t *testing.T) {
	addr, got := fakeSMTP(t)
	host, port, _ := net.SplitHostPort(addr)
	c := Config{Host: host, Port: port, From: "BugSentry <no-reply@bugsentry.test>"}
	sent, err := c.Send("bob@bugsentry.test", "Olive invited you\r\nBcc: evil@x", "Accept:\nhttp://app.test/invite/abc")
	if err != nil || !sent {
		t.Fatalf("send: %v %v", sent, err)
	}
	msg := <-got
	for _, want := range []string{"MAIL FROM:<no-reply@bugsentry.test>", "RCPT TO:<bob@bugsentry.test>", "Subject: Olive invited you  Bcc: evil@x", "http://app.test/invite/abc"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message missing %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "\r\nBcc:") {
		t.Error("header injection: subject newline was not neutralized")
	}
	if sent, err := (Config{}).Send("x@y.z", "s", "b"); sent || err != nil {
		t.Fatalf("disabled config should no-op, got %v %v", sent, err)
	}
}
