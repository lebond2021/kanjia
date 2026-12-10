package runtime

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// FaceFilesReport is the answer to "do the face pictures on disk and the rows in
// the database still describe the same set of files". It is a read-only survey:
// nothing here deletes, moves or rewrites anything.
type FaceFilesReport struct {
	DryRun     bool  `json:"dry_run"`
	Scanned    int   `json:"scanned"`
	Referenced int   `json:"referenced"`
	Orphans    int   `json:"orphans"`
	Missing    int   `json:"missing"`
	Temp       int   `json:"temp"`
	Escaped    int   `json:"escaped"`
	Truncated  bool  `json:"truncated"`
	Refs       int   `json:"refs"`
	TookMS     int64 `json:"took_ms"`
	AtMS       int64 `json:"at_ms"`
	// The samples are deliberately not paths: an operator needs to know whether
	// the problem is one picture or ten thousand, not which person it was.
	SampleOrphans []string `json:"sample_orphans,omitempty"`
	SampleMissing []string `json:"sample_missing,omitempty"`
}

const (
	faceReconcileMaxFiles = 200000
	faceReconcileSample   = 20
)

// ReconcileFaceFiles compares the faces directory with the rows that reference
// it. Two failures matter and they are different:
//
//   - a file nobody references: disk fills up with pictures that can never be
//     shown again. Usually a crash between writing the JPEG and committing the
//     row, or a row deleted without its file.
//   - a reference with no file: the picker shows a broken picture and a rebuild
//     cannot run. Usually a half-restored backup or a manual delete.
//
// It is cancellable and bounded, and it never treats a file it does not
// recognise as garbage: active passes write *.tmp and rename, so a .tmp is
// counted separately rather than as an orphan.
func (r *Runtime) ReconcileFaceFiles(ctx context.Context) (FaceFilesReport, error) {
	start := time.Now()
	rep := FaceFilesReport{DryRun: true, AtMS: start.UnixMilli()}
	root := filepath.Join(r.cfg.DataDir, "faces")
	if r.cfg.DataDir == "" {
		return rep, fmt.Errorf("数据目录没有配置，无法对账")
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		if os.IsNotExist(err) {
			// No faces directory yet: every reference is missing, which is worth
			// saying rather than returning an empty success.
			rep.Missing, rep.SampleMissing = r.countMissingRefs(ctx)
			rep.TookMS = time.Since(start).Milliseconds()
			return rep, nil
		}
		return rep, fmt.Errorf("无法解析人脸目录：%w", err)
	}

	refs, err := r.st.FaceFileRefs(ctx)
	if err != nil {
		return rep, err
	}
	rep.Refs = len(refs)
	// A path may be stored absolute or relative to the data dir; both forms are
	// normalised to the real directory so the comparison is on identity, not on
	// how the row happens to be written.
	wanted := make(map[string]faceFileRefKey, len(refs))
	for _, ref := range refs {
		p := ref.Path
		if !filepath.IsAbs(p) {
			p = filepath.Join(r.cfg.DataDir, p)
		}
		p = filepath.Clean(p)
		if real, err := filepath.EvalSymlinks(p); err == nil {
			p = real
		}
		if _, ok := wanted[p]; !ok {
			wanted[p] = faceFileRefKey{kind: ref.Kind, id: ref.ID}
		}
	}

	seen := make(map[string]bool, len(wanted))
	walkErr := filepath.WalkDir(realRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			// A directory we cannot read is a finding, not a reason to abandon
			// the whole survey.
			return nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if d.IsDir() {
			return nil
		}
		rep.Scanned++
		if rep.Scanned > faceReconcileMaxFiles {
			rep.Truncated = true
			return filepath.SkipAll
		}
		// A symlink that points outside the faces tree would let a row display
		// a file from anywhere on the host. Count it; do not follow it.
		if d.Type()&fs.ModeSymlink != 0 {
			target, terr := filepath.EvalSymlinks(path)
			if terr != nil || !strings.HasPrefix(target, realRoot+string(os.PathSeparator)) {
				rep.Escaped++
				return nil
			}
			path = target
		}
		seen[path] = true
		if strings.HasSuffix(path, ".tmp") {
			rep.Temp++
			return nil
		}
		if _, ok := wanted[path]; ok {
			rep.Referenced++
			return nil
		}
		rep.Orphans++
		if len(rep.SampleOrphans) < faceReconcileSample {
			rep.SampleOrphans = append(rep.SampleOrphans, filepath.Base(path))
		}
		return nil
	})
	if walkErr != nil && walkErr != filepath.SkipAll {
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		return rep, fmt.Errorf("扫描人脸目录：%w", walkErr)
	}

	for p, ref := range wanted {
		if seen[p] {
			continue
		}
		rep.Missing++
		if len(rep.SampleMissing) < faceReconcileSample {
			rep.SampleMissing = append(rep.SampleMissing, fmt.Sprintf("%s:%d", ref.kind, ref.id))
		}
	}
	sort.Strings(rep.SampleOrphans)
	sort.Strings(rep.SampleMissing)
	rep.TookMS = time.Since(start).Milliseconds()
	r.log.Info("face files: reconciled", "scanned", rep.Scanned, "referenced", rep.Referenced,
		"orphans", rep.Orphans, "missing", rep.Missing, "temp", rep.Temp, "escaped", rep.Escaped)
	return rep, nil
}

type faceFileRefKey struct {
	kind string
	id   int64
}

// countMissingRefs is used when the faces directory itself is absent: every
// stored path is then missing, and the sample still has to be filled.
func (r *Runtime) countMissingRefs(ctx context.Context) (int, []string) {
	refs, err := r.st.FaceFileRefs(ctx)
	if err != nil {
		return 0, nil
	}
	var sample []string
	for _, ref := range refs {
		if len(sample) < faceReconcileSample {
			sample = append(sample, fmt.Sprintf("%s:%d", ref.Kind, ref.ID))
		}
	}
	sort.Strings(sample)
	return len(refs), sample
}
