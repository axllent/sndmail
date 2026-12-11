package cmd

import (
	"errors"
	"net/smtp"
)

// Custom implementation of LOGIN SMTP authentication
// @see https://gist.github.com/andelf/5118732
type loginAuthS struct {
	username, password string
}

// LoginAuth authentication
func loginAuth(username, password string) smtp.Auth {
	return &loginAuthS{username, password}
}

func (a *loginAuthS) Start(server *smtp.ServerInfo) (string, []byte, error) {
	// Same restriction as Go's smtp.PlainAuth: credentials are sent in
	// cleartext, so require TLS unless the server is localhost.
	if !server.TLS && !isLocalhost(server.Name) {
		return "", nil, errors.New("unencrypted connection")
	}

	return "LOGIN", []byte{}, nil
}

// isLocalhost mirrors net/smtp's unexported isLocalhost
func isLocalhost(name string) bool {
	return name == "localhost" || name == "127.0.0.1" || name == "::1"
}

func (a *loginAuthS) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		switch string(fromServer) {
		case "Username:":
			return []byte(a.username), nil
		case "Password:":
			return []byte(a.password), nil
		default:
			return nil, errors.New("unknown fromServer")
		}
	}

	return nil, nil
}
