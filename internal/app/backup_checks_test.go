package app

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupRestoreRejectsCredentialsEncryptedWithAnotherMasterKey(t *testing.T) {
	source := testApp(t)
	other := testApp(t)
	account := Account{Name: "wrong-key", Token: other.seal("secret-token")}
	if err := source.DB.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	h := source.Router()
	w := call(h, "POST", "/api/backup", `{"password":"backup-password-123"}`, loginForTest(t, h))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	a := testApp(t)
	target := a.Router()
	cookie := loginForTest(t, target)
	got := restoreUploadForTest(t, target, cookie, w.Body.Bytes(), restoreTestPassword, "wrong-key.lgb", "恢复", true)
	if got.Code != 400 || !strings.Contains(got.Body.String(), "主密钥解密") {
		t.Fatal(got.Code, got.Body.String())
	}
	if w := call(target, "GET", "/api/session", "", cookie); w.Code != 200 {
		t.Fatal("backup rejection revoked the original session", w.Code)
	}
}

func TestBackupVerificationNeverSwitchesData(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	raw, _ := restoreArchiveForTest(t)
	verify := func(password string, confirm bool, want int) {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		file, err := form.CreateFormFile("file", "check.lgb")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write(raw); err != nil {
			t.Fatal(err)
		}
		_ = form.WriteField("password", password)
		if confirm {
			_ = form.WriteField("confirm", "恢复")
		}
		_ = form.Close()
		req := httptest.NewRequest("POST", "/api/backup/verify", &body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Cookie", cookie)
		req.Header.Set("X-LedgerGate-Request", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want || (want == 200 && !strings.Contains(w.Body.String(), `"verified":true`)) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	verify("wrong-password-for-verification", false, 400)
	verify(restoreTestPassword, true, 400)
	verify(restoreTestPassword, false, 200)
	var count int64
	if err := a.DB.Model(&Account{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("live accounts changed", count, err)
	}
	if w := call(h, "GET", "/api/session", "", cookie); w.Code != 200 {
		t.Fatal("session revoked", w.Code)
	}
	if w := call(h, "PUT", "/api/backup/automatic", `{"enabled":true,"clock":"03:00","keep":3,"password":"backup-password-123"}`, cookie); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if err := os.MkdirAll(a.automaticBackupDir(), 0700); err != nil {
		t.Fatal(err)
	}
	name := time.Now().UTC().Format(automaticBackupName)
	path := "/api/backup/automatic/" + name + "/verify"
	for _, data := range [][]byte{raw, raw[:20]} {
		if err := os.WriteFile(filepath.Join(a.automaticBackupDir(), name), data, 0600); err != nil {
			t.Fatal(err)
		}
		w := call(h, "POST", path, "", cookie)
		if (len(data) == len(raw) && w.Code != 200) || (len(data) != len(raw) && w.Code != 400) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if w := call(h, "POST", path, "", ""); w.Code != 401 {
		t.Fatal("verification is public")
	}
	if files, err := os.ReadDir(a.automaticBackupDir()); err != nil || len(files) != 1 {
		t.Fatal("verification workspace left behind", err)
	}
}

func TestBackupAlertDedupAndOverdue(t *testing.T) {
	a := testApp(t)
	for _, ch := range []NotificationChannel{{Name: "backup", Type: "webhook", Enabled: true}, {Name: "accounts", Type: "webhook", Enabled: true, Accounts: []uint{1}}} {
		if err := a.DB.Create(&ch).Error; err != nil {
			t.Fatal(err)
		}
	}
	slot := usageDay(time.Now()).Add(3 * time.Hour)
	plan := BackupSchedule{Clock: "03:00", Enabled: true, EnabledAt: slot.Add(-time.Hour), PasswordCipher: "bad-cipher"}
	for range 2 {
		if err := a.saveAutomaticBackup(t.Context(), plan); err == nil {
			t.Fatal("expected failure")
		}
		a.checkBackupOverdue(plan, SyncTask{}, slot.Add(59*time.Minute))
	}
	count := func(model any, want int64) {
		t.Helper()
		var total int64
		if err := a.DB.Model(model).Count(&total).Error; err != nil || total != want {
			t.Fatal(model, err, total, want)
		}
	}
	count(&Alert{}, 1)
	for range 2 {
		a.checkBackupOverdue(plan, SyncTask{}, slot.Add(time.Hour))
	}
	count(&Alert{}, 2)
	count(&NotificationDelivery{}, 2)
	next := slot.AddDate(0, 0, 1)
	a.checkBackupOverdue(plan, SyncTask{LastSuccessAt: &next}, next.Add(time.Hour))
	count(&Alert{}, 2)
	a.checkBackupOverdue(plan, SyncTask{}, next.Add(time.Hour))
	count(&Alert{}, 3)
}
