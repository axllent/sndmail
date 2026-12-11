package cmd

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"net/textproto"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// smtpdIdleTimeout is how long the session waits for the next line of input
// before closing. It does not apply while a message is being relayed.
const smtpdIdleTimeout = time.Minute

// maxMessageSize is the maximum message size (in bytes) accepted in an SMTP
// session, advertised to the client via the EHLO SIZE extension.
// It is a variable so tests can lower it.
var maxMessageSize = 50 << 20

// SMTP transaction struct
type smtpTransaction struct {
	// MailFrom is set once a MAIL command has been accepted. From may still
	// be empty, as `MAIL FROM:<>` (the null sender) is valid.
	MailFrom  bool
	From      string
	To        []string
	DataWrite bool
	Data      bytes.Buffer
	TooLarge  bool
}

func (t *smtpTransaction) reset() {
	*t = smtpTransaction{}
}

// a line (or the end of input) read from the client
type inputLine struct {
	text string
	eof  bool
	err  error
}

// Read lines from r in the background, so the session can apply an idle
// timeout without sharing state between goroutines.
func readLines(r io.Reader, done <-chan struct{}) <-chan inputLine {
	ch := make(chan inputLine)

	go func() {
		defer close(ch)

		scanner := bufio.NewScanner(r)
		// Allow long lines (eg: unwrapped HTML) up to the maximum message size,
		// rather than bufio.Scanner's default 64 KiB.
		scanner.Buffer(make([]byte, 0, 64*1024), maxMessageSize+2)

		for scanner.Scan() {
			select {
			case ch <- inputLine{text: scanner.Text()}:
			case <-done:
				return
			}
		}

		select {
		case ch <- inputLine{eof: true, err: scanner.Err()}:
		case <-done:
		}
	}()

	return ch
}

// Runs a SMTP session in the foreground
func stdinSMTPD() {
	os.Exit(smtpSession(os.Stdin, os.Stdout, smtpdIdleTimeout))
}

// smtpSession runs an SMTP session reading commands from in and writing
// responses to out, returning the process exit code.
func smtpSession(in io.Reader, out io.Writer, idleTimeout time.Duration) int {
	done := make(chan struct{})
	defer close(done)

	lines := readLines(in, done)

	write := func(code int, msg string) {
		_, _ = fmt.Fprintf(out, "%d %s\r\n", code, msg)
	}

	var tx smtpTransaction

	badCommands := 0

	idle := time.NewTimer(idleTimeout)
	defer idle.Stop()

	write(220, "sndmail-smtpd ready")

	for {
		idle.Reset(idleTimeout)

		var line inputLine
		select {
		case line = <-lines:
		case <-idle.C:
			write(421, fmt.Sprintf("4.4.2 %s Error: timeout exceeded", config.Hostname))
			return 11
		}

		if line.eof {
			if line.err != nil {
				write(421, fmt.Sprintf("4.4.2 %s Error: %v", config.Hostname, line.err))
				return 1
			}
			// stdin closed
			write(421, fmt.Sprintf("4.4.2 %s Error: connection closed", config.Hostname))
			return 0
		}

		text := line.text

		if tx.DataWrite {
			if text == "." {
				if tx.TooLarge {
					write(552, "5.3.4 Error: message file too big")
				} else if err := smtpWrapper(tx.From, tx.To, tx.Data.Bytes()); err != nil {
					write(smtpReplyFromError(err))
				} else {
					write(250, "2.0.0 Ok: message queued")
				}
				tx.reset()
				continue
			}

			// SMTP standard input will append an extra dot to any line which starts with a dot, so remove it again
			if strings.HasPrefix(text, "..") {
				text = text[1:]
			}

			if !tx.TooLarge {
				tx.Data.WriteString(text)
				tx.Data.WriteString("\r\n")
				if tx.Data.Len() > maxMessageSize {
					// keep reading until the end of DATA, but discard the message
					tx.TooLarge = true
					tx.Data = bytes.Buffer{}
				}
			}
			continue
		}

		verb, args := readSMTP(text)

		switch verb {

		case "HELO":
			if args == "" {
				write(501, "Syntax: HELO hostname")
				continue
			}
			// HELO/EHLO implies a reset of any transaction in progress
			// see: https://www.rfc-editor.org/rfc/rfc5321#section-4.1.4
			tx.reset()
			// https://tools.ietf.org/html/rfc2821#section-4.1.1.1
			write(250, config.Hostname)

		case "EHLO":
			if args == "" {
				write(501, "Syntax: EHLO hostname")
				continue
			}
			tx.reset()
			badCommands = 0

			// multiline response: all but the last line use "250-"
			// see: https://www.rfc-editor.org/rfc/rfc5321#section-4.2.1
			_, _ = fmt.Fprintf(out, "250-%s\r\n", config.Hostname)
			write(250, fmt.Sprintf("SIZE %d", maxMessageSize))

		case "MAIL":
			// The MAIL command starts off a new mail transaction
			// see: https://tools.ietf.org/html/rfc2821#section-4.1.1.2
			if tx.MailFrom {
				write(503, "5.5.1 Error: nested MAIL command")
				continue
			}
			from, err := parseMailFrom(args)
			if err != nil {
				write(501, "5.5.4 Syntax: MAIL FROM:<address>")
				continue
			}
			if size := mailSizeParam(args); size > maxMessageSize {
				write(552, "5.3.4 Error: message file too big")
				continue
			}
			tx.MailFrom = true
			tx.From = from
			write(250, "2.1.0 Ok")

		case "RCPT":
			// https://tools.ietf.org/html/rfc2821#section-4.1.1.3
			if !tx.MailFrom {
				write(503, "5.5.1 Error: need MAIL command")
				continue
			}
			to, err := getAddressArg("TO", args)
			if err != nil {
				write(501, "5.5.4 Syntax: RCPT TO:<address>")
				continue
			}
			tx.To = append(tx.To, to.Address)
			write(250, "2.1.5 Ok")

		case "DATA":
			if !tx.MailFrom {
				write(503, "5.5.1 Error: need MAIL command")
				continue
			}
			if len(tx.To) == 0 {
				write(503, "5.5.1 Error: need RCPT command")
				continue
			}
			write(354, "End data with <CR><LF>.<CR><LF>")
			tx.DataWrite = true

		case "RSET":
			// Reset the connection
			// see: https://tools.ietf.org/html/rfc2821#section-4.1.1.5
			tx.reset()
			write(250, "2.0.0 Ok")

		case "VRFY":
			// Since this is a commonly abused SPAM aid, it's better to just
			// default to 252 (apparent validity / could not verify).
			// see: https://tools.ietf.org/html/rfc2821#section-4.1.1.6
			write(252, "But it was worth a shot, right?")

		// see: https://tools.ietf.org/html/rfc2821#section-4.1.1.7
		case "EXPN":
			write(252, "Maybe, maybe not")

		case "NOOP":
			// NOOP doesn't do anything
			// see: https://tools.ietf.org/html/rfc2821#section-4.1.1.9
			write(250, "2.0.0 Ok")

		case "QUIT":
			write(221, "2.0.0 Good bye")
			return 0

		default:
			write(500, "Syntax error, command unrecognised")
			badCommands++
			if badCommands > 3 {
				write(500, "Too many unrecognized commands")
				return 1
			}
		}
	}
}

// Convert an error from relaying a message into an SMTP reply. Replies from
// the relay server are passed through with their original code, any other
// error (eg: connection or TLS failure) is reported as a temporary failure.
func smtpReplyFromError(err error) (int, string) {
	var tpErr *textproto.Error
	if errors.As(err, &tpErr) && tpErr.Code >= 400 && tpErr.Code < 600 {
		return tpErr.Code, singleLine(tpErr.Msg)
	}

	return 451, "4.3.0 Error: " + singleLine(err.Error())
}

// Collapse whitespace (including newlines) so a message fits on one reply line
func singleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func readSMTP(line string) (string, string) {
	var args string
	command := strings.SplitN(line, " ", 2)

	verb := strings.ToUpper(command[0])
	if len(command) > 1 {
		args = command[1]
	}

	return verb, args
}

var pathRegex = regexp.MustCompile(`<([^@>]+@[^@>]+)>`)

// GetAddressArg extracts the address value from a supplied SMTP argument
// for handling MAIL FROM:address@example.com and RCPT TO:address@example.com
func getAddressArg(argName string, args string) (*mail.Address, error) {
	argSplit := strings.SplitN(args, ":", 2)
	if len(argSplit) == 2 && strings.ToUpper(argSplit[0]) == argName {

		path := pathRegex.FindString(argSplit[1])
		if path == "" {
			return nil, fmt.Errorf("couldn't find valid FROM path in %v", argSplit[1])
		}

		return mail.ParseAddress(path)
	}

	return nil, fmt.Errorf("bad arguments")
}

var nullSenderRegex = regexp.MustCompile(`(?i)^FROM:\s*<>(\s|$)`)

// Parse the MAIL FROM argument, returning an empty string for the null sender (<>)
func parseMailFrom(args string) (string, error) {
	if nullSenderRegex.MatchString(args) {
		return "", nil
	}

	from, err := getAddressArg("FROM", args)
	if err != nil {
		return "", err
	}

	return from.Address, nil
}

var sizeParamRegex = regexp.MustCompile(`(?i)\sSIZE=(\d+)`)

// Return the value of the MAIL FROM SIZE= parameter (RFC 1870), or 0 if not set
func mailSizeParam(args string) int {
	m := sizeParamRegex.FindStringSubmatch(args)
	if m == nil {
		return 0
	}

	size, err := strconv.Atoi(m[1])
	if err != nil {
		// too large to parse
		return maxMessageSize + 1
	}

	return size
}
