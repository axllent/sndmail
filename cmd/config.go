package cmd

import (
	"bufio"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

var (
	config Config

	// configFile is an explicit config file path set via `-C <file>`
	configFile string
)

// configEnvVar is the environment variable which can specify the config file path
const configEnvVar = "SNDMAIL_CONFIG"

// Config struct
type Config struct {
	Hostname      string
	From          string
	SMTPHost      string
	SMTPPort      int
	STARTTLS      bool
	AllowInsecure bool
	Auth          string
	Username      string
	Password      string
	Aliases       map[string]string
	LogFile       string
}

// Generate the config
func initConfig() error {
	explicitConf := explicitConfigFile()

	// load from sndmail.conf if exists
	v, err := loadFromConfigFile(explicitConf)
	if err != nil {
		return err
	}

	config.SMTPHost = v["smtp-host"]

	i, err := strconv.Atoi(v["smtp-port"])
	if err != nil {
		return err
	}

	config.SMTPPort = i
	config.STARTTLS = strToBool(v["starttls"])
	config.AllowInsecure = strToBool(v["allow-insecure"])
	config.Auth = strings.ToLower(v["auth-type"])
	config.Username = v["auth-user"]
	config.Password = v["auth-pass"]
	config.Aliases = loadAliasMap(explicitConf)
	if config.From == "" {
		config.From = v["from"]
	}
	config.LogFile = v["log-file"]

	return nil
}

// Return the explicitly configured config file path, if any. The `-C` flag
// takes precedence over the SNDMAIL_CONFIG environment variable.
func explicitConfigFile() string {
	if configFile != "" {
		return configFile
	}

	return os.Getenv(configEnvVar)
}

// Load the configuration file. If explicitConf is set, that file must exist
// and be readable, otherwise the default paths are searched (if found).
func loadFromConfigFile(explicitConf string) (map[string]string, error) {
	config.Hostname = "localhost"
	hostname, err := os.Hostname()
	if err == nil {
		config.Hostname = hostname
	}

	userName := "unknown"
	curUser, err := user.Current()
	if err == nil {
		userName = curUser.Username
	}

	from := userName + "@" + config.Hostname

	// default values
	c := map[string]string{
		"smtp-host":      "localhost",
		"smtp-port":      "25",
		"starttls":       "false",
		"allow-insecure": "false",
		"auth-type":      "none",
		"auth-user":      "",
		"auth-pass":      "",
		"from":           from,
		"log-file":       "",
	}

	confFile := explicitConf
	if confFile != "" {
		if !isFile(confFile) {
			return c, fmt.Errorf("config file %s not found", confFile)
		}
	} else {
		confFile, err = findConfig("sndmail.conf")
		if err != nil {
			return c, nil
		}
	}

	file, err := os.Open(confFile) // #nosec
	if err != nil {
		if explicitConf != "" {
			return c, fmt.Errorf("error opening config file: %w", err)
		}
		return c, nil
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if equal := strings.Index(line, "="); equal >= 0 {
			if key := strings.TrimSpace(line[:equal]); len(key) > 0 {
				_, validKey := c[key]
				if !validKey {
					continue
				}

				value := ""
				if len(line) > equal {
					value = strings.TrimSpace(line[equal+1:])
				}
				c[key] = value
			}
		}
	}

	if err := scanner.Err(); err != nil {
		if explicitConf != "" {
			return c, fmt.Errorf("error reading config file: %w", err)
		}
		return c, nil
	}

	return c, nil
}

// Load an aliases map if aliases file is found. If an explicit config file
// is used, an aliases file in the same directory takes precedence over the
// default paths.
func loadAliasMap(explicitConf string) map[string]string {
	c := map[string]string{}

	aliasFile := ""
	if explicitConf != "" {
		if f := filepath.Join(filepath.Dir(explicitConf), "aliases"); isFile(f) {
			aliasFile = f
		}
	}

	if aliasFile == "" {
		var err error
		aliasFile, err = findConfig("aliases")
		if err != nil {
			return c
		}
	}

	file, err := os.Open(aliasFile) // #nosec
	if err != nil {
		return c
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if equal := strings.Index(line, ":"); equal >= 0 {
			if key := strings.ToLower(strings.TrimSpace(line[:equal])); len(key) > 0 {
				value := ""
				if len(line) > equal {
					value = strings.ToLower(strings.TrimSpace(line[equal+1:]))
				}
				c[key] = value
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return c
	}

	return c
}

// Convert a string to a boolean value
func strToBool(v string) bool {
	v = strings.ToLower(v)
	return v == "true" || v == "yes" || v == "y" || v == "1"
}

// FindConfig will attempt to locate a file within default paths.
// The current working directory is intentionally not searched: sendmail is
// invoked from arbitrary (potentially attacker-writable) directories, and a
// config file there could redirect mail or set an arbitrary log-file path.
func findConfig(name string) (string, error) {
	paths := []string{"/etc", "/usr/local/etc"}

	for _, p := range paths {
		test := filepath.Join(p, name)
		if isFile(test) {
			return test, nil
		}
	}

	return "", fmt.Errorf("config %s not found", name)
}

// Return if a path is a file
func isFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}

	return true
}
