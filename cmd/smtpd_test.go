package cmd

import (
	"bufio"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// run an SMTP session with the given client lines, returning the output and exit code
func runSession(t *testing.T, lines ...string) (string, int) {
	t.Helper()
	var out strings.Builder
	in := strings.NewReader(strings.Join(lines, "\r\n") + "\r\n")
	code := smtpSession(in, &out, 5*time.Second)
	return out.String(), code
}

// return the reply lines from the session output (excluding the greeting)
func replies(out string) []string {
	r := strings.Split(strings.TrimRight(out, "\r\n"), "\r\n")
	return r[1:]
}

// scriptedRelay accepts one connection, replying to RCPT with rcptReply and
// waiting dotDelay before accepting the end of DATA.
func scriptedRelay(t *testing.T, rcptReply string, dotDelay time.Duration) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		w := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
		r := bufio.NewReader(conn)
		inData := false
		w("220 relay")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case inData && line == ".":
				inData = false
				time.Sleep(dotDelay)
				w("250 2.0.0 queued as 123")
			case inData:
			case strings.HasPrefix(line, "RCPT"):
				w(rcptReply)
			case line == "DATA":
				inData = true
				w("354 go")
			case line == "QUIT":
				w("221 bye")
				return
			default:
				w("250 ok")
			}
		}
	}()

	return ln.Addr().(*net.TCPAddr).Port
}

func TestSMTPD_EHLOMultilineResponse(t *testing.T) {
	config = Config{Hostname: "test.local"}
	out, code := runSession(t, "EHLO client", "QUIT")
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	r := replies(out)
	if r[0] != "250-test.local" {
		t.Errorf("expected first EHLO line to be a continuation, got %q", r[0])
	}
	if !strings.HasPrefix(r[1], "250 SIZE ") {
		t.Errorf("expected final EHLO line '250 SIZE ...', got %q", r[1])
	}
}

func TestSMTPD_DeliversMessage(t *testing.T) {
	port, result := fakeSMTP(t)
	config = Config{Hostname: "test.local", SMTPHost: "127.0.0.1", SMTPPort: port}

	out, code := runSession(t,
		"EHLO client",
		"MAIL FROM:<sender@example.com> SIZE=100",
		"RCPT TO:<rcpt@example.com>",
		"DATA",
		"Subject: test",
		"",
		"..leading dot",
		"body",
		".",
		"QUIT",
	)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, out)
	}
	if !strings.Contains(out, "250 2.0.0 Ok: message queued") {
		t.Fatalf("expected message to be queued, got:\n%s", out)
	}

	got := <-result
	if got[0] != "rcpt@example.com" {
		t.Errorf("unexpected recipients %q", got[0])
	}
	// the client dot-unstuffs, then net/smtp dot-stuffs again on the way out
	if !strings.Contains(got[1], "\n..leading dot\nbody\n") {
		t.Errorf("unexpected data:\n%s", got[1])
	}
}

func TestSMTPD_NullSender(t *testing.T) {
	port, result := fakeSMTP(t)
	config = Config{Hostname: "test.local", SMTPHost: "127.0.0.1", SMTPPort: port, From: "default@example.com"}

	out, _ := runSession(t,
		"MAIL FROM:<>",
		"RCPT TO:<rcpt@example.com>",
		"DATA",
		"Subject: bounce",
		"",
		"body",
		".",
		"QUIT",
	)
	r := replies(out)
	if r[0] != "250 2.1.0 Ok" {
		t.Fatalf("expected null sender to be accepted, got %q", r[0])
	}
	if !strings.Contains(out, "250 2.0.0 Ok: message queued") {
		t.Fatalf("expected message to be queued, got:\n%s", out)
	}
	if got := <-result; !strings.Contains(got[1], "From: <default@example.com>") {
		t.Errorf("expected From header to use the configured address, got:\n%s", got[1])
	}
}

func TestSMTPD_CommandSequencing(t *testing.T) {
	config = Config{Hostname: "test.local"}
	out, _ := runSession(t,
		"RCPT TO:<a@example.com>",   // 503 need MAIL
		"DATA",                      // 503 need MAIL
		"MAIL FROM:<a@example.com>", // 250
		"MAIL FROM:<b@example.com>", // 503 nested
		"DATA",                      // 503 need RCPT
		"RCPT TO:invalid",           // 501 syntax
		"RCPT TO:<c@example.com>",   // 250
		"RSET",                      // 250
		"RCPT TO:<c@example.com>",   // 503 need MAIL (reset)
		"MAIL FROM:<b@example.com>", // 250 (allowed after RSET)
		"EHLO client",               // 250- / 250 SIZE (resets)
		"RCPT TO:<c@example.com>",   // 503 need MAIL (reset by EHLO)
		"MAIL FROM:invalid",         // 501 syntax
		"MAIL FROM:<a@example.com> SIZE=999999999999999999999", // 552 too big
		"QUIT",
	)

	want := []string{"503", "503", "250", "503", "503", "501", "250", "250", "503", "250", "250-", "250 SIZE", "503", "501", "552", "221"}
	got := replies(out)
	if len(got) != len(want) {
		t.Fatalf("expected %d replies, got %d:\n%s", len(want), len(got), out)
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("reply %d: expected %q, got %q", i, want[i], got[i])
		}
	}
}

func TestSMTPD_RelayRejectionCodePassedThrough(t *testing.T) {
	port := scriptedRelay(t, "550 5.1.1 User unknown", 0)
	config = Config{Hostname: "test.local", SMTPHost: "127.0.0.1", SMTPPort: port}

	out, _ := runSession(t, "MAIL FROM:<a@example.com>", "RCPT TO:<b@example.com>", "DATA", "x", ".", "QUIT")
	if !strings.Contains(out, "\r\n550 5.1.1 User unknown\r\n") {
		t.Errorf("expected relay's 550 reply to be passed through, got:\n%s", out)
	}
}

func TestSMTPD_RelayUnavailableIsTemporaryFailure(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close() // nothing listening
	config = Config{Hostname: "test.local", SMTPHost: "127.0.0.1", SMTPPort: port}

	out, _ := runSession(t, "MAIL FROM:<a@example.com>", "RCPT TO:<b@example.com>", "DATA", "x", ".", "QUIT")
	if !strings.Contains(out, "\r\n451 4.3.0 Error: ") {
		t.Errorf("expected 451 temporary failure, got:\n%s", out)
	}
}

func TestSMTPD_LongLineAccepted(t *testing.T) {
	port, result := fakeSMTP(t)
	config = Config{Hostname: "test.local", SMTPHost: "127.0.0.1", SMTPPort: port}

	long := strings.Repeat("x", 200*1024) // > bufio.Scanner's default 64 KiB
	out, code := runSession(t, "MAIL FROM:<a@example.com>", "RCPT TO:<b@example.com>", "DATA", "Subject: long", "", long, ".", "QUIT")
	if code != 0 || !strings.Contains(out, "250 2.0.0 Ok: message queued") {
		t.Fatalf("expected long line to be accepted (exit %d):\n%.500s", code, out)
	}
	if got := <-result; !strings.Contains(got[1], long) {
		t.Error("long line was not relayed intact")
	}
}

func TestSMTPD_MessageTooLarge(t *testing.T) {
	orig := maxMessageSize
	maxMessageSize = 1024
	t.Cleanup(func() { maxMessageSize = orig })
	config = Config{Hostname: "test.local"}

	out, code := runSession(t,
		"MAIL FROM:<a@example.com>",
		"RCPT TO:<b@example.com>",
		"DATA",
		strings.Repeat("x", 600),
		strings.Repeat("x", 600),
		".",
		"NOOP", // session continues after the rejected message
		"QUIT",
	)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	if !strings.Contains(out, "\r\n552 5.3.4 ") {
		t.Errorf("expected 552 message too big, got:\n%s", out)
	}
	if !strings.Contains(out, "\r\n250 2.0.0 Ok\r\n221 ") {
		t.Errorf("expected session to continue after rejection, got:\n%s", out)
	}
}

func TestSMTPD_IdleTimeout(t *testing.T) {
	config = Config{Hostname: "test.local"}
	in, w := io.Pipe() // never written to
	t.Cleanup(func() { _ = w.Close() })

	var out strings.Builder
	start := time.Now()
	code := smtpSession(in, &out, 100*time.Millisecond)

	if code != 11 {
		t.Errorf("expected exit 11, got %d", code)
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("idle timeout took too long: %s", time.Since(start))
	}
	if !strings.Contains(out.String(), "421 4.4.2 test.local Error: timeout exceeded") {
		t.Errorf("expected 421 timeout, got:\n%s", out.String())
	}
}

func TestSMTPD_SlowRelayDoesNotTriggerIdleTimeout(t *testing.T) {
	port := scriptedRelay(t, "250 ok", 500*time.Millisecond)
	config = Config{Hostname: "test.local", SMTPHost: "127.0.0.1", SMTPPort: port}

	in := strings.NewReader("MAIL FROM:<a@example.com>\r\nRCPT TO:<b@example.com>\r\nDATA\r\nx\r\n.\r\nQUIT\r\n")
	var out strings.Builder
	code := smtpSession(in, &out, 100*time.Millisecond) // relay takes 5x longer than the idle timeout

	if code != 0 {
		t.Fatalf("expected exit 0, got %d:\n%s", code, out.String())
	}
	if !strings.Contains(out.String(), "250 2.0.0 Ok: message queued") {
		t.Errorf("expected message to be queued, got:\n%s", out.String())
	}
}

func TestSMTPD_StdinClosed(t *testing.T) {
	config = Config{Hostname: "test.local"}
	var out strings.Builder
	code := smtpSession(strings.NewReader(""), &out, time.Second)
	if code != 0 || !strings.Contains(out.String(), "421 4.4.2 test.local Error: connection closed") {
		t.Errorf("unexpected result (exit %d):\n%s", code, out.String())
	}
}

func TestSMTPD_TooManyBadCommands(t *testing.T) {
	config = Config{Hostname: "test.local"}
	out, code := runSession(t, "BAD", "BAD", "BAD", "BAD", "NOOP")
	if code != 1 || !strings.Contains(out, "Too many unrecognized commands") {
		t.Errorf("unexpected result (exit %d):\n%s", code, out)
	}
}
