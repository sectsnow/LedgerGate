package app

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ledgergate/internal/backup"
)

func TestAutomaticBackupScheduleAndRetention(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	var initial struct{ Schedule BackupSchedule }
	w := call(h, "GET", "/api/backup/automatic", "", cookie)
	if err := json.Unmarshal(w.Body.Bytes(), &initial); err != nil || w.Code != 200 || initial.Schedule.Enabled || initial.Schedule.Clock != "03:00" || initial.Schedule.Keep != 7 {
		t.Fatal(w.Code, w.Body.String(), err)
	}
	save := call(h, "PUT", "/api/backup/automatic", `{"enabled":true,"clock":"03:00","keep":1,"password":"backup-password-123"}`, cookie)
	if save.Code != 200 {
		t.Fatal(save.Code, save.Body.String())
	}
	if err := os.MkdirAll(a.automaticBackupDir(), 0700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour).UTC().Format(automaticBackupName)
	for _, name := range []string{old, "manual.lgb"} {
		if err := os.WriteFile(filepath.Join(a.automaticBackupDir(), name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if w = call(h, "POST", "/api/backup/automatic", "", cookie); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var status struct {
		Schedule    BackupSchedule        `json:"schedule"`
		Files       []automaticBackupFile `json:"files"`
		HasPassword bool                  `json:"has_password"`
		Task        SyncTask              `json:"task"`
	}
	w = call(h, "GET", "/api/backup/automatic", "", cookie)
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || w.Code != 200 || !status.HasPassword || len(status.Files) != 1 || status.Files[0].Name == old || status.Task.LastSuccessAt == nil || strings.Contains(w.Body.String(), restoreTestPassword) {
		t.Fatal(w.Code, w.Body.String(), err)
	}
	if _, err := os.Stat(filepath.Join(a.automaticBackupDir(), "manual.lgb")); err != nil {
		t.Fatal("manual archive pruned", err)
	}
	if _, err := os.Stat(filepath.Join(a.automaticBackupDir(), old)); !os.IsNotExist(err) {
		t.Fatal("old automatic archive retained", err)
	}
	file := call(h, "GET", "/api/backup/automatic/"+status.Files[0].Name, "", cookie)
	if file.Code != 200 || !bytes.HasPrefix(file.Body.Bytes(), []byte("LGB2")) {
		t.Fatal("automatic archive not encrypted or downloadable", file.Code)
	}
	if err := backup.RestoreReader(bytes.NewReader(file.Body.Bytes()), restoreTestPassword, filepath.Join(t.TempDir(), "restored #备份")); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 10, 6, 0, 0, 0, usageDay(time.Now()).Location())
	schedule := BackupSchedule{Enabled: true, EnabledAt: now.AddDate(0, 0, -3), Clock: "03:00", PasswordCipher: "fixture"}
	failed := now.Add(-30 * time.Minute)
	if !automaticBackupDue(schedule, SyncTask{}, now) || automaticBackupDue(schedule, SyncTask{LastSuccessAt: &failed}, now) || automaticBackupDue(schedule, SyncTask{Error: "failed", FinishedAt: &failed}, now) || !automaticBackupDue(schedule, SyncTask{Error: "failed", FinishedAt: &failed}, now.Add(time.Hour)) {
		t.Fatal("missed slot, successful slot, or retry interval handled incorrectly")
	}
}

func TestRestoreUploadAllowsTrafficAndRechecksSession(t *testing.T) {
	raw, _ := restoreArchiveForTest(t)
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	reader, writer := io.Pipe()
	defer reader.Close()
	form := multipart.NewWriter(writer)
	req := httptest.NewRequest("POST", "/api/backup/restore", reader)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Cookie", cookie)
	req.Header.Set("X-LedgerGate-Request", "1")
	response := httptest.NewRecorder()
	restoreDone := make(chan struct{})
	go func() { defer close(restoreDone); h.ServeHTTP(response, req) }()
	started, resume := make(chan struct{}), make(chan struct{})
	defer close(resume)
	go func() {
		defer writer.Close()
		file, err := form.CreateFormFile("file", "backup.lgb")
		if err != nil {
			return
		}
		_, _ = file.Write(raw[:32])
		close(started)
		<-resume
		_, _ = file.Write(raw[32:])
		_ = form.WriteField("password", restoreTestPassword)
		_ = form.WriteField("confirm", "恢复")
		_ = form.Close()
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("upload did not start")
	}
	ordinary := make(chan int, 1)
	go func() { ordinary <- call(h, "POST", "/api/logout", "", cookie).Code }()
	select {
	case code := <-ordinary:
		if code != 204 {
			t.Fatalf("ordinary traffic failed during staging: %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ordinary traffic was blocked during upload")
	}
	resume <- struct{}{}
	select {
	case <-restoreDone:
		if response.Code != 401 {
			t.Fatal("restore proceeded with revoked session", response.Code, response.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("restore did not finish")
	}
	var count int64
	if err := a.DB.Model(&Account{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("staged data replaced live data", count, err)
	}
}
