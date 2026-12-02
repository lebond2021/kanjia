package httpapi

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"kanjia/internal/config"
	"kanjia/internal/restore"
	"kanjia/internal/store"
	"kanjia/internal/version"
)

// backupManifest is the first entry of an archive and the thing the restore
// path validates before touching a single live file.
type backupManifest struct {
	App       string          `json:"app"`
	Version   string          `json:"version"`
	CreatedMS int64           `json:"created_ms"`
	Counts    json.RawMessage `json:"counts,omitempty"`
	DBBytes   int64           `json:"db_bytes"`
}

const maxRestoreBytes = 256 << 20

// handleBackup streams a restorable archive: manifest, config.yaml and a
// consistent copy of the database (VACUUM INTO, not a raw file copy).
func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tmp, err := os.CreateTemp("", "kanjia-backup-*.db")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "创建临时文件失败", Code: "internal"})
		return
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	if err := vacuumInto(ctx, s.d.Store, tmpPath); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "导出数据库失败：" + err.Error(), Code: "backup_failed"})
		return
	}
	counts, err := s.d.Store.Counts(ctx)
	if err != nil {
		counts = store.Stats{}
	}
	dbInfo, err := os.Stat(tmpPath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "读取导出文件失败", Code: "internal"})
		return
	}
	countsJSON, _ := json.Marshal(counts)
	manifest := backupManifest{
		App:       "kanjia",
		Version:   version.Version,
		CreatedMS: time.Now().UnixMilli(),
		Counts:    countsJSON,
		DBBytes:   dbInfo.Size(),
	}

	name := "kanjia-backup-" + time.Now().Format("20060102-1504") + ".tar.gz"
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	_ = writeTarBytes(tw, "manifest.json", mustJSON(manifest))
	if b, err := os.ReadFile(s.d.CfgPath); err == nil {
		_ = writeTarBytes(tw, "config.yaml", b)
	}
	if err := writeTarFile(tw, "kanjia.db", tmpPath); err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return
	}
	_ = tw.Close()
	_ = gz.Close()
	_ = s.d.Store.Audit(ctx, "admin", "backup.export", fmt.Sprintf("%d bytes", dbInfo.Size()), clientIP(r, s.d.Cfg.HTTP.TrustProxy))
}

// handleRestore accepts an archive, validates it fully, stages it under
// <data>/restore-pending and asks the service to restart. The swap itself
// happens at boot before SQLite is opened (see internal/restore).
func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRestoreBytes)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "上传失败：" + err.Error(), Code: "bad_upload"})
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "缺少 file 字段", Code: "bad_upload"})
		return
	}
	defer f.Close()

	dir, err := os.MkdirTemp("", "kanjia-restore-*")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "创建临时目录失败", Code: "internal"})
		return
	}
	defer os.RemoveAll(dir)

	if err := extractBackup(f, dir); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "备份包无法解析：" + err.Error(), Code: "bad_archive"})
		return
	}

	// Validate before staging: a bad archive must never reach the boot path.
	manifest, err := readManifest(filepath.Join(dir, "manifest.json"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error(), Code: "bad_archive"})
		return
	}
	dbPath := filepath.Join(dir, "kanjia.db")
	if _, err := os.Stat(dbPath); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "备份包缺少 kanjia.db", Code: "bad_archive"})
		return
	}
	if err := validateBackupDB(r.Context(), dbPath); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "数据库无法打开：" + err.Error(), Code: "bad_archive"})
		return
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	if _, err := os.Stat(cfgPath); err == nil {
		if _, err := config.Load(cfgPath); err != nil {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "配置无法解析：" + err.Error(), Code: "bad_archive"})
			return
		}
	}

	pending := restore.PendingDir(s.d.Cfg.DataDir)
	if err := os.RemoveAll(pending); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "清理暂存目录失败", Code: "internal"})
		return
	}
	if err := os.MkdirAll(pending, 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "创建暂存目录失败", Code: "internal"})
		return
	}
	if err := copyFileTo(dbPath, filepath.Join(pending, "kanjia.db")); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "写入暂存数据库失败", Code: "internal"})
		return
	}
	if _, err := os.Stat(cfgPath); err == nil {
		if err := copyFileTo(cfgPath, filepath.Join(pending, "config.yaml")); err != nil {
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: "写入暂存配置失败", Code: "internal"})
			return
		}
	}
	// Keep the manifest next to the payload so a human can see what was applied.
	_ = os.WriteFile(filepath.Join(pending, "manifest.json"), mustJSON(manifest), 0o600)

	_ = s.d.Store.Audit(r.Context(), "admin", "backup.restore", "staged, restarting", clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "restart": true,
		"message": "备份已校验并暂存，服务将重启以应用（约 3 秒）",
	})
	if s.d.Live != nil {
		s.d.Live.RestartService("restore")
	}
}

func vacuumInto(ctx context.Context, st *store.Store, path string) error {
	if _, err := st.ExecWrite(ctx, `VACUUM INTO ?`, path); err != nil {
		// VACUUM INTO cannot run while another statement is open; one retry
		// after a checkpoint clears the common transient case. Both go through
		// ExecWrite so they queue behind normal writes instead of racing them.
		_, _ = st.ExecWrite(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
		if _, err2 := st.ExecWrite(ctx, `VACUUM INTO ?`, path); err2 != nil {
			return fmt.Errorf("%v / %v", err, err2)
		}
	}
	return nil
}

func validateBackupDB(ctx context.Context, path string) error {
	st, err := store.Open(path)
	if err != nil {
		return err
	}
	defer st.Close()
	_, err = st.Counts(ctx)
	return err
}

func readManifest(path string) (backupManifest, error) {
	var m backupManifest
	b, err := os.ReadFile(path)
	if err != nil {
		return m, errors.New("备份包缺少 manifest.json")
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, errors.New("manifest.json 无法解析")
	}
	if m.App != "kanjia" {
		return m, errors.New("这不是 kanjia 的备份包")
	}
	return m, nil
}

func extractBackup(r io.Reader, dir string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Base(h.Name)
		switch name {
		case "manifest.json", "config.yaml", "kanjia.db":
		default:
			continue // ignore anything else rather than trusting archive paths
		}
		if h.Size > maxRestoreBytes {
			return fmt.Errorf("%s 太大", name)
		}
		out, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, tr); err != nil {
			_ = out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
	}
}

func copyFileTo(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func writeTarBytes(tw *tar.Writer, name string, b []byte) error {
	if err := tw.WriteHeader(&tar.Header{
		Name: name, Mode: 0o600, Size: int64(len(b)), ModTime: time.Now(),
	}); err != nil {
		return err
	}
	_, err := tw.Write(b)
	return err
}

func writeTarFile(tw *tar.Writer, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{
		Name: name, Mode: 0o600, Size: st.Size(), ModTime: st.ModTime(),
	}); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

func mustJSON(v any) []byte {
	b, _ := json.MarshalIndent(v, "", "  ")
	return append(b, '\n')
}

// handleDiagnostics bundles everything support needs into one download: version
// and counts, the settings with secrets redacted, environment probes and the
// last audit rows.
func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	info := s.collectInfo(ctx)
	diag := map[string]any{
		"generated_ms": time.Now().UnixMilli(),
		"version":      info["version"],
		"uptime_sec":   info["uptime_sec"],
		"counts":       info["counts"],
		"storage":      info["storage"],
		"encoder":      info["encoder"],
		"live":         info["live"],
		"motion":       info["motion"],
	}
	settings := s.collectSettings(ctx)
	probes := s.collectProbes(ctx)
	audits, _ := s.d.Store.ListAudit(ctx, 200)

	name := "kanjia-diag-" + time.Now().Format("20060102-1504") + ".tar.gz"
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	_ = writeTarBytes(tw, "info.json", mustJSON(diag))
	_ = writeTarBytes(tw, "settings.json", mustJSON(settings))
	_ = writeTarBytes(tw, "probes.json", mustJSON(probes))
	_ = writeTarBytes(tw, "audit.json", mustJSON(audits))
	if b, err := os.ReadFile(s.d.CfgPath); err == nil {
		_ = writeTarBytes(tw, "config.redacted.yaml", []byte(redactConfigYAML(string(b))))
	}
	_ = tw.Close()
	_ = gz.Close()
	_ = s.d.Store.Audit(ctx, "admin", "diagnostics.export", "", clientIP(r, s.d.Cfg.HTTP.TrustProxy))
}

// redactConfigYAML strips the values of secret-looking keys. It is deliberately
// line-oriented: the file is small and YAML depends on indentation we must keep.
func redactConfigYAML(s string) string {
	secretKeys := []string{"password:", "pass_token:", "refresh_token:", "token:", "webhook_secret:", "secret:", "smtp_pass:", "mqtt_password:"}
	var out strings.Builder
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		redact := false
		for _, k := range secretKeys {
			if strings.HasPrefix(trimmed, k) && len(trimmed) > len(k) {
				redact = true
				break
			}
		}
		if redact {
			indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
			out.WriteString(indent + trimmed[:strings.Index(trimmed, ":")+1] + " \"***\"\n")
			continue
		}
		out.WriteString(line + "\n")
	}
	return strings.TrimSuffix(out.String(), "\n")
}
