package hongguov5

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// reset_test.go — ResetDevice 只删身份文件（设备档案 + 会话令牌），素材保留；
// 文件 / 目录不存在不是错误；真正的删除失败原样返回，且不阻断另一个文件。

func writeResetFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func statMissing(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}

func TestResetDeviceRemovesIdentityKeepsMaterials(t *testing.T) {
	dir := t.TempDir()
	writeResetFixture(t, filepath.Join(dir, "hongguo-device.json"), `{"params":{"device_id":"1"}}`)
	writeResetFixture(t, filepath.Join(dir, "hongguo-sdk-session.json"), `{"token":"t"}`)
	material := filepath.Join(dir, "playback-sdk", "74332", "libmetasec_ml.so")
	writeResetFixture(t, material, "material")

	if err := ResetDevice(dir); err != nil {
		t.Fatalf("ResetDevice: %v", err)
	}
	for _, name := range []string{"hongguo-device.json", "hongguo-sdk-session.json"} {
		if !statMissing(filepath.Join(dir, name)) {
			t.Fatalf("%s 应被移除", name)
		}
	}
	// 素材与设备身份无关：重置不该让下一次取流重新下载官方 APK 分段。
	if _, err := os.Stat(material); err != nil {
		t.Fatalf("素材目录不应被触碰: %v", err)
	}

	// 幂等：身份文件已不在时再调一次仍是成功。
	if err := ResetDevice(dir); err != nil {
		t.Fatalf("第二次 ResetDevice 应为 no-op: %v", err)
	}
}

func TestResetDeviceMissingDirIsNotAnError(t *testing.T) {
	if err := ResetDevice(filepath.Join(t.TempDir(), "never-created")); err != nil {
		t.Fatalf("目录不存在应返回 nil: %v", err)
	}
	// 空目录不能退化成「删当前工作目录下的同名文件」：CWD 里正好躺着身份文件
	// 也不动（没有这条断言，删掉空目录守卫后用例照样通过）。
	cwd := t.TempDir()
	identity := filepath.Join(cwd, "hongguo-device.json")
	writeResetFixture(t, identity, `{"params":{"device_id":"1"}}`)
	t.Chdir(cwd)
	if err := ResetDevice(""); err != nil {
		t.Fatalf("空 dataDir 应返回 nil: %v", err)
	}
	if _, err := os.Stat(identity); err != nil {
		t.Fatalf("空 dataDir 不应触碰当前目录下的身份文件: %v", err)
	}
}

// 删不掉必须原样上抛（os.Remove 对非空目录在所有平台都失败），且无论先后
// 顺序，另一个文件照删——core 据此做到「v5 删除失败不阻断 SDK 设备重置」。
func TestResetDeviceReturnsRemovalFailure(t *testing.T) {
	for _, stubborn := range []string{"hongguo-device.json", "hongguo-sdk-session.json"} {
		t.Run(stubborn, func(t *testing.T) {
			dir := t.TempDir()
			writeResetFixture(t, filepath.Join(dir, stubborn, "child"), "x")
			other := "hongguo-device.json"
			if stubborn == other {
				other = "hongguo-sdk-session.json"
			}
			writeResetFixture(t, filepath.Join(dir, other), "x")

			err := ResetDevice(dir)
			if err == nil || errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("非空目录删不掉应返回错误，实际: %v", err)
			}
			if !statMissing(filepath.Join(dir, other)) {
				t.Fatalf("%s 删不掉不应阻断 %s 的删除", stubborn, other)
			}
		})
	}
}
