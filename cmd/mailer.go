package cmd

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lithammer/shortuuid"
)

// maxMessageSize is the maximum message size (in bytes) accepted, both from
// standard input and in an SMTP session (where it is advertised via the EHLO
// SIZE extension). It is a variable so tests can lower it.
var maxMessageSize = 50 << 20

// errMessageTooLarge is returned when a message exceeds maxMessageSize
var errMessageTooLarge = errors.New("message exceeds maximum size")

// Read a message from r, returning errMessageTooLarge if it exceeds maxMessageSize
func readMessage(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, int64(maxMessageSize)+1))
	if err != nil {
		return nil, err
	}

	if len(body) > maxMessageSize {
		return nil, errMessageTooLarge
	}

	return body, nil
}

// SMTP wrapper will send and optionally log the transaction
func smtpWrapper(from string, to []string, message []byte) error {
	// the null sender (<>) cannot be used for a missing From header
	headerFrom := from
	if headerFrom == "" {
		headerFrom = config.From
	}

	msg, err := injectMissingHeaders(message, headerFrom)
	if err != nil {
		return err
	}

	// Bcc recipients are delivered via the SMTP envelope, so the header must
	// never be sent, otherwise all recipients can see the Bcc addresses.
	msg = stripBccHeaders(msg)

	code, response, err := smtpSend(from, to, msg)

	if config.LogFile != "" {
		now := time.Now().Local()
		ts := now.Format("Jan 02 15:04:05")
		tls := "off"
		if config.STARTTLS {
			tls = "on"
		}
		if err != nil {
			code, response = smtpErrParser(err.Error())
		}

		recipients := strings.Join(to, ",")
		logMsg := fmt.Sprintf("%s host=%s tls=%s from=%s, recipients=%s mailsize=%d, smtpstatus=%d smtpmsg='%s'\n", ts, config.SMTPHost, tls, from, recipients, len(msg), code, response)

		file, err := os.OpenFile(config.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0666) // #nosec
		// silently fail if the log file cannot be opened
		if err == nil {
			defer func() { _ = file.Close() }()
			_, _ = file.Write([]byte(logMsg))
		}
	}

	return err
}

// smtpTimeout is the timeout for establishing an SMTP connection.
const smtpTimeout = 15 * time.Second

// smtpIOTimeout is the maximum time any single read or write on the SMTP
// connection may take, so a stalled relay cannot block sndmail indefinitely.
// It is a variable so tests can shorten it.
var smtpIOTimeout = 30 * time.Second

// deadlineConn sets a fresh deadline before every read and write, acting as an
// idle timeout: slow but progressing transfers continue, stalled ones fail.
type deadlineConn struct {
	net.Conn
	timeout time.Duration
}

func (c *deadlineConn) Read(b []byte) (int, error) {
	if err := c.SetReadDeadline(time.Now().Add(c.timeout)); err != nil {
		return 0, err
	}
	return c.Conn.Read(b)
}

func (c *deadlineConn) Write(b []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(c.timeout)); err != nil {
		return 0, err
	}
	return c.Conn.Write(b)
}

// Send via SMTP
func smtpSend(from string, to []string, msg []byte) (int, string, error) {
	addr := net.JoinHostPort(config.SMTPHost, strconv.Itoa(config.SMTPPort))

	dialer := &net.Dialer{Timeout: smtpTimeout}
	rawConn, err := dialer.DialContext(context.Background(), "tcp", addr)
	if err != nil {
		return 0, "", err
	}

	conn := &deadlineConn{Conn: rawConn, timeout: smtpIOTimeout}

	c, err := smtp.NewClient(conn, config.SMTPHost)
	if err != nil {
		_ = conn.Close()
		return 0, "", err
	}

	defer func() { _ = c.Close() }()

	// Set the hostname for HELO/EHLO before any TLS or auth operations.
	// c.Hello() must be called before other methods; c.StartTLS() internally
	// calls c.hello() which would cause a subsequent c.Hello() to fail.
	// @see https://github.com/axllent/mailpit/pull/556
	if hostname, err := os.Hostname(); err == nil {
		if err := c.Hello(hostname); err != nil {
			return 0, "", fmt.Errorf("error saying HELO/EHLO to %s: %v", addr, err)
		}
	}

	if config.STARTTLS {
		conf := &tls.Config{ServerName: config.SMTPHost, MinVersion: tls.VersionTLS12}

		conf.InsecureSkipVerify = config.AllowInsecure

		if err = c.StartTLS(conf); err != nil {
			return 0, "", err
		}
	}

	var a smtp.Auth

	if config.Auth == "plain" {
		a = smtp.PlainAuth("", config.Username, config.Password, config.SMTPHost)
	}

	if config.Auth == "login" {
		a = loginAuth(config.Username, config.Password)
	}

	if config.Auth == "cram-md5" {
		a = smtp.CRAMMD5Auth(config.Username, config.Password)
	}

	if a != nil {
		if err = c.Auth(a); err != nil {
			return 0, "", err
		}
	}

	if err = c.Mail(from); err != nil {
		return 0, "", err
	}

	for _, addr := range to {
		if err = c.Rcpt(addr); err != nil {
			return 0, "", err
		}
	}

	code, message, err := dataWithResponse(c, msg)
	if err != nil {
		return 0, "", err
	}

	return code, message, c.Quit()
}

// Go's net/smtp Data() only returns an error message. This custom function
// also returns the server's response message so it can be logged.
//
// @see https://github.com/axllent/sndmail/issues/10#issuecomment-2214807859
func dataWithResponse(c *smtp.Client, msg []byte) (int, string, error) {
	id, err := c.Text.Cmd("DATA")
	if err != nil {
		return 0, "", err
	}

	c.Text.StartResponse(id)

	code, message, err := c.Text.ReadResponse(354)
	if err != nil {
		return code, message, err
	}

	c.Text.EndResponse(id)

	w := c.Text.DotWriter()

	if _, err := w.Write(msg); err != nil {
		return 0, "", err
	}

	if err := w.Close(); err != nil {
		return 0, "", err
	}

	return c.Text.ReadResponse(250)
}

// Inject Message-ID and Date if missing. The From address is also
// optionally injected if missing.
func injectMissingHeaders(body []byte, from string) ([]byte, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(body))
	if err != nil {
		// create blank message so lookups don't fail
		msg = &mail.Message{}

		// inject a new blank line before body
		body = append([]byte("\r\n"), body...)
	}

	// add message ID if missing
	if msg.Header.Get("Message-ID") == "" {
		messageID := shortuuid.New() + "@sndmail"
		body = append([]byte("Message-ID: <"+messageID+">\r\n"), body...)
	}

	// add date if missing
	if msg.Header.Get("Date") == "" {
		now := time.Now().Format("Mon, 02 Jan 2006 15:04:05 -0700 (MST)")
		body = append([]byte("Date: "+now+"\r\n"), body...)
	}

	// set From header is missing
	if msg.Header.Get("From") == "" {
		body = append([]byte("From: <"+from+">\r\n"), body...)
	}

	return body, nil
}

// Remove any Bcc and Resent-Bcc headers (including folded continuation lines)
// from the message header section. The rest of the message is left untouched.
func stripBccHeaders(msg []byte) []byte {
	out := make([]byte, 0, len(msg))
	skipping := false
	rest := msg

	for len(rest) > 0 {
		line := rest
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			line = rest[:i+1]
		}

		// a blank line marks the end of the header section
		if len(bytes.TrimRight(line, "\r\n")) == 0 {
			break
		}

		if line[0] == ' ' || line[0] == '\t' {
			// folded continuation of the previous header
			if !skipping {
				out = append(out, line...)
			}
		} else {
			colon := bytes.IndexByte(line, ':')
			if colon < 0 {
				// not a header, so the header section has ended
				break
			}
			name := string(bytes.TrimRight(line[:colon], " \t"))
			skipping = strings.EqualFold(name, "Bcc") || strings.EqualFold(name, "Resent-Bcc")
			if !skipping {
				out = append(out, line...)
			}
		}

		rest = rest[len(line):]
	}

	return append(out, rest...)
}

// error parser for SMTP response messages
func smtpErrParser(s string) (int, string) {
	var re = regexp.MustCompile(`(\d\d\d) (.*)`)
	if re.MatchString(s) {
		matches := re.FindAllStringSubmatch(s, -1)
		for _, m := range matches {
			i, _ := strconv.Atoi(m[1])

			return i, m[2]
		}
	}

	return 0, s
}
