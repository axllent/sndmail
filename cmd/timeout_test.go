package cmd

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"
)

// stallingSMTP accepts one connection, replies normally until it receives a
// line starting with stallOn (or immediately if stallOn is empty), then stops
// responding without closing the connection.
func stallingSMTP(t *testing.T, stallOn string) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { close(done); _ = ln.Close() })

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		stall := func() { <-done }
		if stallOn == "" {
			stall()
			return
		}

		w := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
		r := bufio.NewReader(conn)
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
					if stallOn == "." {
						stall()
						return
					}
					inData = false
					w("250 ok")
				}
				continue
			}
			if strings.HasPrefix(line, stallOn) {
				stall()
				return
			}
			if line == "DATA" {
				inData = true
				w("354 go")
				continue
			}
			w("250 ok")
		}
	}()

	return ln.Addr().(*net.TCPAddr).Port
}

func TestSmtpSend_StalledRelayTimesOut(t *testing.T) {
	orig := smtpIOTimeout
	smtpIOTimeout = 200 * time.Millisecond
	t.Cleanup(func() { smtpIOTimeout = orig })

	// "" = no greeting, "." = no response to end of DATA
	for _, stallOn := range []string{"", "EHLO", "MAIL", "RCPT", "DATA", "."} {
		t.Run("stall on "+stallOn, func(t *testing.T) {
			config = Config{SMTPHost: "127.0.0.1", SMTPPort: stallingSMTP(t, stallOn)}

			done := make(chan error, 1)
			go func() {
				_, _, err := smtpSend("a@example.com", []string{"b@example.com"}, []byte("Subject: x\r\n\r\nbody"))
				done <- err
			}()

			select {
			case err := <-done:
				if err == nil {
					t.Fatal("expected a timeout error")
				}
				if ne, ok := err.(net.Error); ok && !ne.Timeout() {
					t.Fatalf("expected a timeout error, got %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("smtpSend did not time out on a stalled relay")
			}
		})
	}
}
