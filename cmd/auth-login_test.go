package cmd

import (
	"net/smtp"
	"testing"
)

func TestLoginAuth_Start(t *testing.T) {
	tests := []struct {
		name    string
		server  smtp.ServerInfo
		wantErr bool
	}{
		{"remote without TLS", smtp.ServerInfo{Name: "mail.example.com"}, true},
		{"remote IP without TLS", smtp.ServerInfo{Name: "192.0.2.1"}, true},
		{"remote with TLS", smtp.ServerInfo{Name: "mail.example.com", TLS: true}, false},
		{"localhost without TLS", smtp.ServerInfo{Name: "localhost"}, false},
		{"127.0.0.1 without TLS", smtp.ServerInfo{Name: "127.0.0.1"}, false},
		{"::1 without TLS", smtp.ServerInfo{Name: "::1"}, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mech, _, err := loginAuth("user", "pass").Start(&tc.server)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected unencrypted connection to be refused")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if mech != "LOGIN" {
				t.Fatalf("expected LOGIN mechanism, got %q", mech)
			}
		})
	}
}

// LOGIN must behave the same as Go's PLAIN for every case
func TestLoginAuth_MatchesPlainAuth(t *testing.T) {
	for _, s := range []smtp.ServerInfo{
		{Name: "mail.example.com"},
		{Name: "mail.example.com", TLS: true},
		{Name: "localhost"},
		{Name: "127.0.0.1"},
		{Name: "::1"},
	} {
		_, _, loginErr := loginAuth("u", "p").Start(&s)
		_, _, plainErr := smtp.PlainAuth("", "u", "p", s.Name).Start(&s)
		if (loginErr == nil) != (plainErr == nil) {
			t.Errorf("%+v: LOGIN err=%v, PLAIN err=%v", s, loginErr, plainErr)
		}
	}
}
