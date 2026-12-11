package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestExplicitConfigFile_FlagOverridesEnv(t *testing.T) {
	t.Setenv(configEnvVar, "/env/sndmail.conf")

	configFile = "/flag/sndmail.conf"
	defer func() { configFile = "" }()

	if got := explicitConfigFile(); got != "/flag/sndmail.conf" {
		t.Fatalf("expected -C to take precedence, got %q", got)
	}
}

func TestExplicitConfigFile_Env(t *testing.T) {
	t.Setenv(configEnvVar, "/env/sndmail.conf")
	configFile = ""

	if got := explicitConfigFile(); got != "/env/sndmail.conf" {
		t.Fatalf("expected env var path, got %q", got)
	}
}

func TestLoadFromConfigFile_Explicit(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "sndmail.conf")
	writeFile(t, conf, "smtp-host = mail.example.com\nsmtp-port = 2525\nunknown = x\n")

	c, err := loadFromConfigFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	if c["smtp-host"] != "mail.example.com" || c["smtp-port"] != "2525" {
		t.Fatalf("unexpected config: %v", c)
	}
	if _, ok := c["unknown"]; ok {
		t.Error("unknown keys should be ignored")
	}
}

func TestLoadFromConfigFile_ExplicitMissing(t *testing.T) {
	if _, err := loadFromConfigFile(filepath.Join(t.TempDir(), "missing.conf")); err == nil {
		t.Fatal("expected error for missing explicit config file")
	}
}

func TestLoadFromConfigFile_ExplicitDirectory(t *testing.T) {
	if _, err := loadFromConfigFile(t.TempDir()); err == nil {
		t.Fatal("expected error when explicit config is a directory")
	}
}

func TestLoadFromConfigFile_IgnoresWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "sndmail.conf"), "smtp-host = attacker.example.com\n")
	t.Chdir(dir)

	c, err := loadFromConfigFile("")
	if err != nil {
		t.Fatal(err)
	}
	if c["smtp-host"] == "attacker.example.com" {
		t.Fatal("config file in the working directory must not be loaded")
	}
}

func TestLoadAliasMap_ExplicitConfigDir(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "sndmail.conf")
	writeFile(t, conf, "")
	writeFile(t, filepath.Join(dir, "aliases"), "Root: Admin@Example.com\n")

	a := loadAliasMap(conf)
	if a["root"] != "admin@example.com" {
		t.Fatalf("expected alias from config directory, got %v", a)
	}
}

func TestLoadAliasMap_IgnoresWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "aliases"), "evil: attacker@example.com\n")
	t.Chdir(dir)

	if a := loadAliasMap(""); a["evil"] != "" {
		t.Fatal("aliases file in the working directory must not be loaded")
	}
}
