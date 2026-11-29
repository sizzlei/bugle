package setup

import "testing"

func basePayload() setupPayload {
	return setupPayload{
		Endpoint: "127.0.0.1", Port: 3306, Database: "harbinger",
		User: "harbinger", Password: "pw",
		InstallUser: "root", InstallPassword: "root",
		CreateServiceAccount: true,
		BootstrapAdminEmail:  "admin@example.com",
		ConfigPassphrase:     "pass-1234",
	}
}

func TestValidateFinalize(t *testing.T) {
	p := basePayload()
	if err := p.validateFinalize(); err != nil {
		t.Fatalf("정상 입력이 거부됐습니다: %v", err)
	}
	if p.ServiceAccountHost != "%" {
		t.Fatalf("호스트 기본값은 %% 여야 합니다: %q", p.ServiceAccountHost)
	}

	t.Setenv("HARBINGER_CONFIG_PASSPHRASE", "")
	bad := []func(*setupPayload){
		func(p *setupPayload) { p.User = "har'binger" },
		func(p *setupPayload) { p.Database = "harbinger`; DROP" },
		func(p *setupPayload) { p.ServiceAccountHost = "10.0.0.1' OR '1" },
		func(p *setupPayload) { p.InstallUser = "" },
		func(p *setupPayload) { p.InstallPassword = "" },
		func(p *setupPayload) { p.BootstrapAdminEmail = "" },
		func(p *setupPayload) { p.BootstrapAdminEmail = "not-an-email" },
		func(p *setupPayload) { p.ConfigPassphrase = "" },
		func(p *setupPayload) { p.ConfigPassphrase = "short" },
		func(p *setupPayload) { p.Port = 0 },
		func(p *setupPayload) { p.Timezone = "Mars/Base" },
		func(p *setupPayload) { p.DBTLS = "yes" },
	}
	for i, mutate := range bad {
		p := basePayload()
		mutate(&p)
		if err := p.validateFinalize(); err == nil {
			t.Errorf("case %d: 잘못된 입력이 통과했습니다", i)
		}
	}
}

func TestPassphraseFallsBackToEnv(t *testing.T) {
	t.Setenv("HARBINGER_CONFIG_PASSPHRASE", "from-env-123")
	p := basePayload()
	p.ConfigPassphrase = ""
	if err := p.validateFinalize(); err != nil {
		t.Fatalf("env 패스프레이즈로 통과해야 합니다: %v", err)
	}
	if p.passphrase() != "from-env-123" {
		t.Fatal("env 로 폴백하지 않았습니다")
	}
}

func TestClearInstallCredentials(t *testing.T) {
	p := basePayload()
	p.clearInstallCredentials()
	if p.InstallUser != "" || p.InstallPassword != "" {
		t.Fatal("설치 계정 정보가 지워지지 않았습니다")
	}
	if p.User == "" || p.Password == "" {
		t.Fatal("서비스 계정은 남아 있어야 합니다")
	}
}

func TestDefaults(t *testing.T) {
	p := basePayload()
	if err := p.validateFinalize(); err != nil {
		t.Fatal(err)
	}
	if p.Timezone != "Asia/Seoul" {
		t.Fatalf("시간대 기본값: %q", p.Timezone)
	}
	if !p.slackVerify() {
		t.Fatal("Slack 본인 확인 기본값은 켬이어야 합니다")
	}
	off := false
	p.SlackVerify = &off
	if p.slackVerify() {
		t.Fatal("끈 값이 반영되지 않았습니다")
	}
}
