package web

import (
	"mime"
	"net/http"
	"path"

	"github.com/zhyzx35607/branchdock/internal/stash_files"
)

func (h *handler) stashFiles(w http.ResponseWriter, r *http.Request) {
	matches, err := stash_files.Search(h.repo.Root(), r.URL.Query().Get("query"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, matches)
}

func (h *handler) stashFilePreview(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	result, err := stash_files.Preview(h.repo.Root(), query.Get("ref"), query.Get("file"), query.Get("version"), query.Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) stashFileDownload(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	file := query.Get("file")
	data, err := stash_files.Read(h.repo.Root(), query.Get("ref"), file, query.Get("version"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(file)}))
	_, _ = w.Write(data)
}
