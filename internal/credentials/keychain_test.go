// keychain/reseal 单测（批次二百七十六）：command provider 取钥/失败语义、
// 加载链优先级、设定密封行重封双面覆盖。
package credentials

import (
	"context"
	"encoding/hex"
	"testing"
)

func TestLoadMasterKeyCommand(t *testing.T) {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i)
	}
	hexKey := hex.EncodeToString(k)

	// printf 直出 hex（argv 直 exec 形态）。
	got, err := LoadMasterKeyCommand(context.Background(), "printf %s "+hexKey)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.b) != string(k) {
		t.Fatal("命令取钥应解析一致")
	}
	// 命令失败：报错拒启（绝不生成新钥冒充）。
	if _, err := LoadMasterKeyCommand(context.Background(), "false"); err == nil {
		t.Fatal("命令失败应报错")
	}
	// 空命令拒。
	if _, err := LoadMasterKeyCommand(context.Background(), "  "); err == nil {
		t.Fatal("空命令应拒")
	}
	// 输出非法（非 hex/base64）拒。
	if _, err := LoadMasterKeyCommand(context.Background(), "printf %%s notakey"); err == nil {
		t.Fatal("非法密钥输出应拒")
	}
}

func TestLoadMasterKeyChainPriority(t *testing.T) {
	dir := t.TempDir()
	k := make([]byte, 32)
	hexKey := hex.EncodeToString(k)

	// env 优先于 command。
	got, err := LoadMasterKeyChain(context.Background(), hexKey, "printf %s 00", dir)
	if err != nil || string(got.b) != string(k) {
		t.Fatalf("env 应优先: %v", err)
	}
	// 无 env 时 command 生效。
	got, err = LoadMasterKeyChain(context.Background(), "", "printf %s "+hexKey, dir)
	if err != nil || string(got.b) != string(k) {
		t.Fatalf("command 应生效: %v", err)
	}
}

func TestResealSettingPrefix(t *testing.T) {
	oldKey, err := LoadMasterKey(hex.EncodeToString(make([]byte, 32)), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	newRaw := make([]byte, 32)
	for i := range newRaw {
		newRaw[i] = 0xff
	}
	newKey, err := LoadMasterKey(hex.EncodeToString(newRaw), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	db := openKeyTestDB(t)
	sealedOld, err := oldKey.Seal("llm", "api_key", []byte("sk-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO bq_setting (key, value) VALUES (?, ?)", "llm.profile_key.p1", sealedOld).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO bq_setting (key, value) VALUES (?, ?)", "unrelated.key", "plain").Error; err != nil {
		t.Fatal(err)
	}

	rotated, failed, err := ResealSettingPrefix(context.Background(), db, "llm.profile_key.", "llm", "api_key", oldKey, newKey)
	if err != nil || rotated != 1 || failed != 0 {
		t.Fatalf("重封应 1/0: %d/%d err=%v", rotated, failed, err)
	}
	// 新钥可解、旧钥不可解、非前缀行未动。
	var val string
	db.Raw("SELECT value FROM bq_setting WHERE key = ?", "llm.profile_key.p1").Scan(&val)
	if plain, err := newKey.Open("llm", "api_key", val); err != nil || string(plain) != "sk-secret" {
		t.Fatalf("新钥应可解: %s err=%v", plain, err)
	}
	if _, err := oldKey.Open("llm", "api_key", val); err == nil {
		t.Fatal("旧钥不应可解（重封未生效？）")
	}
	db.Raw("SELECT value FROM bq_setting WHERE key = ?", "unrelated.key").Scan(&val)
	if val != "plain" {
		t.Fatal("非前缀行不应被触碰")
	}
}
