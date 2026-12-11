package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/axllent/ghru/v2"
	"github.com/spf13/pflag"
)

var (
	displayVersion bool
	doUpdate       bool

	ghruConf = ghru.Config{
		Repo:           "axllent/sndmail",
		ArchiveName:    "sndmail-{{.OS}}-{{.Arch}}",
		BinaryName:     "sndmail",
		CurrentVersion: Version,
	}
)

func initArgs() {
	// Artificially generate the help screen to simplify the formatting.
	pflag.Usage = func() {
		fmt.Printf("sndmail %s: sendmail emulator (https://github.com/axllent/sndmail)\n\n", Version)
		fmt.Printf("Usage: %s [flags] [recipients] < message\n\n", os.Args[0])
		fmt.Println(`Options:
  -A val       Ignored
  -B type      Ignored
  -bm          Read mail from standard input (default)
  -bs          Handle SMTP commands on standard input
  -C file      Use alternate configuration file (or set SNDMAIL_CONFIG)
  -c           Ignored
  -D file      Ignored
  -d val       Ignored
  -F name      Ignored
  -f addr      Set the envelope sender address
  -G           Ignored
  -h hops      Ignored
  -I           Ignored
  -i           Ignored
  -L tag       Ignored
  -M val       Ignored
  -m           Ignored
  -N dsn       Ignored
  -n           Ignored
  -O opt=val   Ignored
  -o opt       Ignored
  -Q reason    Ignored
  -s           Ignored
  -em          Ignored
  -ep          Ignored
  -eq          Ignored
  -p proto     Ignored
  -q[time]     Ignored
  -R ret       Ignored
  -r addr      Set the envelope sender address (obsolete alias of -f)
  -t           Read message for recipients
  -U           Ignored
  -V envid     Ignored
  -v           Ignored
  -X file      Ignored
  -x           Ignored
  --help       Display this help
  --version    Display version and update information
  --update     Update sndmail to the latest version`)
	}

	// Given limitation in Go's default flag package (cannot handle single dash with
	// multiple characters), we use pflag in order to artificially handle `-bs`.
	// Flags which take a value in sendmail must also take a value here,
	// otherwise the value is left over and treated as a recipient.
	pflag.StringP("long-A", "A", "", "Ignored")
	pflag.StringP("long-B", "B", "", "Ignored")
	// handles -bm & -bs
	pflag.StringP("long-b", "b", "", "Handle SMTP commands on standard input")
	pflag.StringVarP(&configFile, "long-C", "C", "", "Use alternate configuration file")
	pflag.BoolP("long-c", "c", false, "Ignored")
	pflag.StringP("long-D", "D", "", "Ignored")
	pflag.StringP("long-d", "d", "", "Ignored")
	pflag.StringP("long-from", "F", "", "Ignored")
	pflag.StringVarP(&fromAddress, "from", "f", "", "Set the envelope sender address")
	pflag.BoolP("long-G", "G", false, "Ignored")
	// -h is the hop count in sendmail, so help is only available via --help
	pflag.StringP("long-h", "h", "", "Ignored")
	pflag.BoolP("long-I", "I", false, "Ignored")
	pflag.BoolP("long-i", "i", false, "Ignored")
	pflag.StringP("long-L", "L", "", "Ignored")
	pflag.StringP("long-M", "M", "", "Ignored")
	pflag.BoolP("long-m", "m", false, "Ignored")
	pflag.StringP("long-N", "N", "", "Ignored")
	pflag.BoolP("long-n", "n", false, "Ignored")
	pflag.StringP("long-O", "O", "", "Ignored")
	pflag.StringP("long-o", "o", "", "Ignored")
	pflag.StringP("long-Q", "Q", "", "Ignored")
	pflag.BoolP("long-s", "s", false, "Ignored")
	pflag.StringP("long-e", "e", "", "Ignored")
	pflag.StringP("long-p", "p", "", "Ignored")
	// -q may be used with or without an (attached) interval, eg: -q or -q1h
	pflag.StringP("long-q", "q", "", "Ignored")
	pflag.Lookup("long-q").NoOptDefVal = " "
	pflag.StringP("long-R", "R", "", "Ignored")
	// -r is an obsolete alias of -f
	pflag.StringVarP(&fromAddressObsolete, "long-r", "r", "", "Set the envelope sender address")
	pflag.BoolVarP(&recipientsFromMessage, "long-t", "t", false, "Read message for recipients")
	pflag.BoolP("long-U", "U", false, "Ignored")
	pflag.StringP("long-V", "V", "", "Ignored")
	pflag.BoolP("long-v", "v", false, "Ignored")
	pflag.StringP("long-X", "X", "", "Ignored")
	pflag.BoolP("long-x", "x", false, "Ignored")
	pflag.Bool("help", false, "")
	pflag.BoolVar(&displayVersion, "version", false, "Display version information")
	pflag.BoolVar(&doUpdate, "update", false, "Update sndmail to the latest version")

	_ = pflag.CommandLine.Parse(normalizeArgs(os.Args[1:]))

	if showHelp, _ := pflag.CommandLine.GetBool("help"); showHelp {
		pflag.Usage()
		os.Exit(0)
	}

	if displayVersion {
		fmt.Printf("Version: %s\n", Version)

		release, err := ghruConf.Latest()
		if err != nil {
			fmt.Printf("Error checking for latest release: %s\n", err)
			os.Exit(1)
		}

		// The latest version is the same version
		if release.Tag == Version {
			os.Exit(0)
		}

		// A newer release is available
		fmt.Printf(
			"Update available: %s\nRun `%s --update` to update (requires read/write access to install directory).\n",
			release.Tag,
			os.Args[0],
		)
		os.Exit(0)
	}

	if doUpdate {
		// Update the application
		rel, err := ghruConf.SelfUpdate()
		if err != nil {
			fmt.Printf("Error updating: %s\n", err)
			os.Exit(1)
		}

		fmt.Printf("Updated %s to version %s\n", os.Args[0], rel.Tag)
		os.Exit(0)
	}

	v, err := checkParam("long-b", "b", []string{"s", "m"})
	if err == nil {
		smtpViaInput = v == "s"
	}

	_, _ = checkParam("long-e", "e", []string{"m", "p", "q"})
}

// Rewrite sendmail's `-q<time>` to `-q=<time>`, as pflag would otherwise
// parse the attached value as further shorthand flags (eg: `-q1h` as -1 -h).
func normalizeArgs(args []string) []string {
	out := make([]string, len(args))
	copy(out, args)

	for i, a := range out {
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-q") && len(a) > 2 && a[2] != '=' {
			out[i] = "-q=" + a[2:]
		}
	}

	return out
}

// Simple function to limit the short flags to valid options
func checkParam(long, short string, options []string) (string, error) {
	if v, err := pflag.CommandLine.GetString(long); err == nil {
		if v != "" {
			for _, o := range options {
				if v == o {
					return o, nil
				}
			}

			errorMsg := fmt.Sprintf("unknown shorthand flag: '-%s%s", short, v)
			fmt.Println(errorMsg)
			pflag.Usage()
			fmt.Println(errorMsg)
			os.Exit(1)
		}
	}

	return "", fmt.Errorf("%s not set", short)
}
