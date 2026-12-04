package core

// v5profile_test.go — 单集三 host 与画像阶梯的纯逻辑（不联网、不依赖 cgo）。

import (
	"testing"
)

func TestSingleShapesOrderAndProfile(t *testing.T) {
	shapes := singleShapes("74532", "7.4.5.32")
	if len(shapes) != 3 {
		t.Fatalf("shapes = %d, want 3", len(shapes))
	}
	wantHosts := []string{
		"https://reading.snssdk.com",
		"https://api5-normal-sinfonlineb.fqnovel.com",
		"https://api5-normal-lf.fqnovel.com",
	}
	for i, want := range wantHosts {
		if shapes[i].Host != want {
			t.Fatalf("shape[%d].Host = %q, want %q", i, shapes[i].Host, want)
		}
		// 画像必须三处同源：三个 host 用同一档，否则签名与 query 会错位。
		if shapes[i].VersionCode != "74532" || shapes[i].VersionName != "7.4.5.32" {
			t.Fatalf("shape[%d] profile = %s/%s", i, shapes[i].VersionCode, shapes[i].VersionName)
		}
	}
	if shapes[0].Method != "POST" || shapes[0].Path == "" {
		t.Fatalf("unexpected shape: %+v", shapes[0])
	}
}

func TestV5ProfileEscalation(t *testing.T) {
	t.Setenv("HONGGUO_V5_PROFILE", "")
	code, name := v5ProfileEscalation()
	if code != "74732" || name != "7.4.7.32" {
		t.Fatalf("escalation = %s/%s, want 74732/7.4.7.32", code, name)
	}
	// 用户显式指定画像时不擅自升级。
	t.Setenv("HONGGUO_V5_PROFILE", "74332")
	if code, _ := v5ProfileEscalation(); code != "" {
		t.Fatalf("escalation should be disabled when profile pinned, got %q", code)
	}
}

// 阶梯只能补一次：备选档必须与默认档不同，否则等于重复打同一个请求浪费设备配额。
func TestV5ProfileEscalationDiffersFromDefault(t *testing.T) {
	t.Setenv("HONGGUO_V5_PROFILE", "")
	code, _ := v5ProfileEscalation()
	defCode, _ := v5Profile()
	if code == defCode {
		t.Fatalf("escalation duplicates default profile %q", code)
	}
}
