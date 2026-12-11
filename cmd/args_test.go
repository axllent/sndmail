package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

// parse the given arguments as sndmail would, returning the leftover
// positional arguments (recipients)
func parseArgs(t *testing.T, args ...string) []string {
	t.Helper()

	origArgs, origFlags := os.Args, pflag.CommandLine
	t.Cleanup(func() {
		os.Args, pflag.CommandLine = origArgs, origFlags
		fromAddress, fromAddressObsolete, configFile = "", "", ""
		recipientsFromMessage, smtpViaInput = false, false
	})

	os.Args = append([]string{"sndmail"}, args...)
	pflag.CommandLine = pflag.NewFlagSet("sndmail", pflag.ContinueOnError)
	initArgs()

	return pflag.Args()
}

func TestArgs_FlagValuesAreNotRecipients(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"-B", "8BITMIME", "a@example.com"}, "a@example.com"},
		{[]string{"-B8BITMIME", "a@example.com"}, "a@example.com"},
		{[]string{"-C", "/tmp/sndmail.conf", "a@example.com"}, "a@example.com"},
		{[]string{"-d0.1", "a@example.com"}, "a@example.com"},
		{[]string{"-F", "Full Name", "a@example.com"}, "a@example.com"},
		{[]string{"-L", "tag", "a@example.com"}, "a@example.com"},
		{[]string{"-N", "never", "a@example.com"}, "a@example.com"},
		{[]string{"-N", "success,failure", "a@example.com"}, "a@example.com"},
		{[]string{"-oi", "a@example.com"}, "a@example.com"},
		{[]string{"-odb", "a@example.com"}, "a@example.com"},
		{[]string{"-oem", "a@example.com"}, "a@example.com"},
		{[]string{"-p", "ESMTP", "a@example.com"}, "a@example.com"},
		{[]string{"-q", "a@example.com"}, "a@example.com"},
		{[]string{"-q1h", "a@example.com"}, "a@example.com"},
		{[]string{"-R", "hdrs", "a@example.com"}, "a@example.com"},
		{[]string{"-r", "s@example.com", "a@example.com"}, "a@example.com"},
		{[]string{"-V", "envid", "a@example.com"}, "a@example.com"},
		{[]string{"-X", "/tmp/log", "a@example.com"}, "a@example.com"},
		{[]string{"-Am", "a@example.com"}, "a@example.com"},
		{[]string{"-c", "a@example.com"}, "a@example.com"},
		{[]string{"-D", "/tmp/debug", "a@example.com"}, "a@example.com"},
		{[]string{"-G", "a@example.com"}, "a@example.com"},
		{[]string{"-h", "5", "a@example.com"}, "a@example.com"},
		{[]string{"-h5", "a@example.com"}, "a@example.com"},
		{[]string{"-I", "a@example.com"}, "a@example.com"},
		{[]string{"-MrESMTP", "a@example.com"}, "a@example.com"},
		{[]string{"-O", "DeliveryMode=b", "a@example.com"}, "a@example.com"},
		{[]string{"-Q", "reason", "a@example.com"}, "a@example.com"},
		{[]string{"-s", "a@example.com"}, "a@example.com"},
		{[]string{"-x", "a@example.com"}, "a@example.com"},
		{[]string{"-i", "-t"}, ""},
		{[]string{"-t", "-i", "-f", "s@example.com", "a@example.com", "b@example.com"}, "a@example.com,b@example.com"},
	}

	for _, tc := range tests {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			if got := strings.Join(parseArgs(t, tc.args...), ","); got != tc.want {
				t.Errorf("expected recipients %q, got %q", tc.want, got)
			}
		})
	}
}

func TestArgs_SenderFlags(t *testing.T) {
	parseArgs(t, "-r", "obsolete@example.com", "a@example.com")
	if fromAddressObsolete != "obsolete@example.com" {
		t.Errorf("expected -r to set the sender, got %q", fromAddressObsolete)
	}

	parseArgs(t, "-fsender@example.com", "a@example.com")
	if fromAddress != "sender@example.com" {
		t.Errorf("expected -f to set the sender, got %q", fromAddress)
	}
}

func TestArgs_SMTPOnStdin(t *testing.T) {
	parseArgs(t, "-bs")
	if !smtpViaInput {
		t.Error("expected -bs to enable SMTP on stdin")
	}
}
