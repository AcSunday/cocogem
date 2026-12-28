package learning

import (
	"strings"
	"testing"
)

func TestRedactSecrets(t *testing.T) {
	// Construct the synthetic PEM marker at run time so the tracked-file
	// credential scan stays useful without exempting any test source.
	keyType := "RSA PRIVATE KEY"
	in := strings.Join([]string{
		"Use key sk-proj-abcdefghijklmnopqrstuvwxyz123456",
		"GitHub ghp_1234567890abcdefghij12345",
		"Header Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.abcdef123456.signature789012",
		"aws AKIAIOSFODNN7EXAMPLE",
		"api_key=super_secret_value_12345",
		"-----BEGIN " + keyType + "-----\nMIIE...\n-----END " + keyType + "-----",
		"normal text: 导出 CSV 检查 UTF-8 BOM",
	}, "\n")

	out, n := RedactSecrets(in)
	if n < 5 {
		t.Fatalf("expected at least 5 redactions, got %d: %s", n, out)
	}
	for _, secret := range []string{
		"sk-proj-abcdefghijklmnopqrstuvwxyz123456",
		"ghp_1234567890abcdefghij12345",
		"eyJhbGciOiJIUzI1NiJ9",
		"AKIAIOSFODNN7EXAMPLE",
		"super_secret_value_12345",
		"BEGIN RSA PRIVATE KEY",
	} {
		if strings.Contains(out, secret) {
			t.Errorf("secret leaked in redacted output: %q\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "导出 CSV 检查 UTF-8 BOM") {
		t.Fatalf("non-secret content was lost: %s", out)
	}
}

func TestClassifyChatIntent(t *testing.T) {
	cases := []struct {
		msg  string
		want ChatIntent
	}{
		{"以后交付表格都检查 UTF-8 BOM", IntentExplicitHabit},
		{"Always start replies with a 3-line summary.", IntentExplicitHabit},
		{"这次先帮我改这个文件", IntentNone},
		{"临时跳过测试，先看看效果", IntentNone},
		{"不对，Excel 打开还是乱码了", IntentImplicitCorrection},
		{"帮我写一个二分查找函数", IntentNone},
	}
	for _, tc := range cases {
		if got := ClassifyChatIntent(tc.msg); got != tc.want {
			t.Errorf("ClassifyChatIntent(%q) = %q, want %q", tc.msg, got, tc.want)
		}
	}
}

func TestNormalizeDormantKeyAndCJK(t *testing.T) {
	k1 := NormalizeDormantKey(TypeHabit, ScopeGlobal, "", "", "交付 CSV 时先检查 UTF-8 BOM！")
	k2 := NormalizeDormantKey(TypeHabit, ScopeGlobal, "", "", "  交付 CSV 时先检查 utf-8 bom ")
	if k1 == "" || k1 != k2 {
		t.Fatalf("expected stable dormant keys, got %q vs %q", k1, k2)
	}
	kProj := NormalizeDormantKey(TypeHabit, ScopeProject, "", "ws-1", "交付 CSV 时先检查 UTF-8 BOM")
	if kProj == k1 {
		t.Fatalf("project and global dormant keys must differ")
	}
	if !HasCJK("导出表格乱码") {
		t.Fatal("expected HasCJK true for Chinese")
	}
	if HasCJK("export csv utf8 bom") {
		t.Fatal("expected HasCJK false for ASCII")
	}
}

func TestDefaultUnlimitedAndCustomDailyLimit(t *testing.T) {
	def := DefaultSettings()
	if def.DailyTokenLimit != 0 || def.HasDailyLimit() {
		t.Fatalf("expected default unlimited budget, got %+v", def)
	}
	capped := LearningSettings{DailyTokenLimit: 2_000_000}
	if !capped.HasDailyLimit() || capped.DailyTokenLimit != 2_000_000 {
		t.Fatalf("expected explicit daily limit, got %+v", capped)
	}
}
