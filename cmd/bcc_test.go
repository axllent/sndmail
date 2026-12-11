package cmd

import (
	"bufio"
	"net"
	"strings"
	"testing"
)

func TestStripBccHeaders(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{
			name: "simple CRLF",
			in:   "To: a@example.com\r\nBcc: secret@example.com\r\nSubject: hi\r\n\r\nbody\r\n",
			want: "To: a@example.com\r\nSubject: hi\r\n\r\nbody\r\n",
		},
		{
			name: "LF line endings and case insensitive",
			in:   "To: a@example.com\nBCC: secret@example.com\nSubject: hi\n\nbody\n",
			want: "To: a@example.com\nSubject: hi\n\nbody\n",
		},
		{
			name: "folded header",
			in:   "Bcc: one@example.com,\r\n two@example.com,\r\n\tthree@example.com\r\nSubject: hi\r\n\r\nbody",
			want: "Subject: hi\r\n\r\nbody",
		},
		{
			name: "multiple and Resent-Bcc, other folded headers kept",
			in:   "Subject: a\r\n long subject\r\nBcc: x@example.com\r\nResent-Bcc: y@example.com\r\nBcc : z@example.com\r\nTo: a@example.com\r\n\r\nbody",
			want: "Subject: a\r\n long subject\r\nTo: a@example.com\r\n\r\nbody",
		},
		{
			name: "Bcc in body is untouched",
			in:   "Subject: hi\r\n\r\nBcc: body@example.com\r\n",
			want: "Subject: hi\r\n\r\nBcc: body@example.com\r\n",
		},
		{
			name: "similar header names are kept",
			in:   "X-Bcc: keep@example.com\r\nBccx: keep@example.com\r\n\r\nbody",
			want: "X-Bcc: keep@example.com\r\nBccx: keep@example.com\r\n\r\nbody",
		},
		{
			name: "headers only, no body",
			in:   "Subject: hi\r\nBcc: secret@example.com\r\n",
			want: "Subject: hi\r\n",
		},
		{
			name: "no headers",
			in:   "just text\r\nBcc: body@example.com\r\n",
			want: "just text\r\nBcc: body@example.com\r\n",
		},
		{
			name: "empty",
			in:   "",
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(stripBccHeaders([]byte(tc.in))); got != tc.want {
				t.Errorf("got:\n%q\nwant:\n%q", got, tc.want)
			}
		})
	}
}

// fakeSMTP accepts a single session and returns the envelope recipients and DATA
func fakeSMTP(t *testing.T) (port int, result chan [2]string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	result = make(chan [2]string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		r := bufio.NewReader(conn)
		w := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
		var rcpts []string
		var data strings.Builder
		inData := false

		w("220 fake")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if inData {
				if line == "." {
					inData = false
					w("250 ok")
					continue
				}
				_, _ = data.WriteString(line + "\n")
				continue
			}
			switch {
			case strings.HasPrefix(line, "EHLO"), strings.HasPrefix(line, "HELO"):
				w("250 fake")
			case strings.HasPrefix(line, "RCPT TO:"):
				rcpts = append(rcpts, strings.Trim(line[8:], "<>"))
				w("250 ok")
			case line == "DATA":
				inData = true
				w("354 go")
			case line == "QUIT":
				w("221 bye")
				result <- [2]string{strings.Join(rcpts, ","), data.String()}
				return
			default:
				w("250 ok")
			}
		}
	}()

	return ln.Addr().(*net.TCPAddr).Port, result
}

func TestSmtpWrapper_BccNotSent(t *testing.T) {
	port, result := fakeSMTP(t)
	config = Config{SMTPHost: "127.0.0.1", SMTPPort: port}

	msg := "To: a@example.com\nBcc: secret@example.com\nSubject: hi\n\nbody\n"
	if err := smtpWrapper("f@example.com", []string{"a@example.com", "secret@example.com"}, []byte(msg)); err != nil {
		t.Fatal(err)
	}

	got := <-result
	if got[0] != "a@example.com,secret@example.com" {
		t.Errorf("expected Bcc recipient in envelope, got %q", got[0])
	}
	if strings.Contains(strings.ToLower(got[1]), "bcc") {
		t.Errorf("Bcc header must not be sent, got:\n%s", got[1])
	}
	if !strings.Contains(got[1], "Subject: hi") {
		t.Errorf("expected other headers to be sent, got:\n%s", got[1])
	}
}
