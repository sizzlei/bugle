package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func sampleConfig() *Config {
	return &Config{
		InstanceID:       "11111111-2222-3333-4444-555555555555",
		SetupCompletedYN: true,
		Repository: RepositoryConfig{
			Endpoint: "127.0.0.1", Port: 3306, User: "harbinger", Password: "pw", Database: "harbinger",
		},
		EncryptionProvider: "local",
	}
}

func TestWriteAndLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "config.enc.json")
	if err := WriteToFileWith(path, sampleConfig(), "pass-1234"); err != nil {
		t.Fatal(err)
	}
	stat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Mode().Perm() != 0o600 {
		t.Fatalf("권한이 0600 이 아닙니다: %v", stat.Mode().Perm())
	}

	t.Setenv(PassphraseEnv, "pass-1234")
	loaded, err := LoadFromFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Repository.Password != "pw" || loaded.Repository.Database != "harbinger" {
		t.Fatalf("복호화 값이 다릅니다: %+v", loaded.Repository)
	}

	t.Setenv(PassphraseEnv, "wrong")
	if _, err := LoadFromFile(path); !errors.Is(err, ErrInvalidPassphrase) {
		t.Fatalf("다른 패스프레이즈는 ErrInvalidPassphrase 여야 합니다: %v", err)
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := LoadFromFile(filepath.Join(t.TempDir(), "none.json")); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("ErrFileNotFound 여야 합니다: %v", err)
	}
}

func TestValidateRejectsKMS(t *testing.T) {
	c := sampleConfig()
	c.SchemaVersion = CurrentSchemaVersion
	c.EncryptionProvider = "kms"
	if err := c.Validate(); !errors.Is(err, ErrUnknownProvider) {
		t.Fatalf("kms 는 지원하지 않아야 합니다: %v", err)
	}
}

func TestLoadRejectsOpenDataDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	path := filepath.Join(dir, "config.enc.json")
	if err := WriteToFileWith(path, sampleConfig(), "pass-1234"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFromFileWith(path, "pass-1234"); !errors.Is(err, ErrDirPermission) {
		t.Fatalf("0755 디렉터리는 ErrDirPermission 이어야 합니다: %v", err)
	}
}

func TestValidateTLSMode(t *testing.T) {
	c := sampleConfig()
	c.SchemaVersion = CurrentSchemaVersion
	for _, ok := range []string{"", "preferred", "skip-verify", "true"} {
		c.Repository.TLS = ok
		if err := c.Validate(); err != nil {
			t.Errorf("%q 는 허용돼야 합니다: %v", ok, err)
		}
	}
	c.Repository.TLS = "false; DROP"
	if err := c.Validate(); !errors.Is(err, ErrInvalidTLSMode) {
		t.Fatalf("잘못된 TLS 모드: %v", err)
	}
}
