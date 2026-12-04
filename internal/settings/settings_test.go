package settings

import "testing"

func TestNormalize(t *testing.T) {
	cases := []struct {
		key, in, want string
		ok            bool
	}{
		{KeyServerTimezone, "UTC", "UTC", true},
		{KeyServerTimezone, "Nowhere/City", "", false},
		{KeyServerTimezone, "", "", false},
		{KeyCookieSecure, "on", "false", true}, // 해석 못 하면 false
		{KeyCookieSecure, "TRUE", "true", true},
		{KeyTrustedProxies, " 10.0.0.0/8 , 192.168.1.10 ", "10.0.0.0/8,192.168.1.10", true},
		{KeyTrustedProxies, "10.0.0.0/8,evil", "", false},
		{KeyProxyHeader, "X-Forwarded-For", "X-Forwarded-For", true},
		{KeyProxyHeader, "X Bad", "", false},
		{KeyLoginMaxFailures, "5", "5", true},
		{KeyLoginMaxFailures, "1", "", false},
		{"encryption_key", "x", "", false}, // 설정 화면 항목이 아님
	}
	for _, c := range cases {
		got, err := Normalize(c.key, c.in)
		if (err == nil) != c.ok || (c.ok && got != c.want) {
			t.Errorf("Normalize(%s, %q) = %q, %v; want %q ok=%v", c.key, c.in, got, err, c.want, c.ok)
		}
	}
}

func TestDefaultsValid(t *testing.T) {
	for _, d := range Defs {
		if _, err := Normalize(d.Key, d.Default); err != nil {
			t.Errorf("%s 기본값이 검증을 통과하지 못합니다: %v", d.Key, err)
		}
	}
}
