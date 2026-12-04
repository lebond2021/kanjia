package httpapi

import (
	"fmt"
	"net/http"

	"kanjia/internal/runtime"
)

// handleRebuildFaces re-embeds enrolled faces that were produced by a different
// recognizer. Vectors cannot be converted between models (128-d SFace vs 512-d
// ArcFace), so the rebuild works from the stored crop: detect, align, embed
// again.
func (s *Server) handleRebuildFaces(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "runtime_unavailable"})
		return
	}
	ctx := r.Context()
	res, err := s.d.Live.RebuildFaces(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "rebuild_failed", "message": err.Error()})
		return
	}
	_ = s.d.Store.Audit(ctx, "admin", "faces.rebuild",
		fmt.Sprintf("model=%s scanned=%d updated=%d failed=%d", res.Model, res.Scanned, res.Updated, res.Failed), "")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"result":  res,
		"message": faceRebuildMessage(res),
	})
}

// faceRebuildMessage turns the counts into the one sentence the UI shows.
func faceRebuildMessage(res runtime.RebuildReport) string {
	switch {
	case res.Scanned == 0:
		return "库里的人脸已经是当前模型的特征，不用重算"
	case res.Updated == 0:
		return "旧特征没能在缩略图里重新找到脸，建议给这几个人重新录入一张照片"
	default:
		return fmt.Sprintf("重算了 %d 张人脸特征（%s）", res.Updated, res.Model)
	}
}
