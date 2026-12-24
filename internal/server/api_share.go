package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/samanx10/brench/internal/render"
)

// Share endpoints: SVG posters, Open Graph cards and badges for runs,
// comparisons and LLM runs.
//
//	GET /api/tests/{id}/poster.svg | og.svg | badge.svg
//	GET /api/compare/{id}/poster.svg | og.svg | badge.svg
//	GET /api/llm/{id}/poster.svg | og.svg | badge.svg
//
// Query: theme=light|dark (posters and cards), download=1 (attachment).
// The result is fetched in-process from the JSON endpoint each workstream owns
// (/api/tests/{id}/results, /api/compare/{id}, /api/llm/{id}), so these routes
// work with whatever storage those endpoints use.
func (s *Server) shareRoutes() {
	for _, kind := range []struct{ prefix, source string }{
		{"/api/tests/", "/api/tests/%s/results"},
		{"/api/compare/", "/api/compare/%s"},
		{"/api/llm/", "/api/llm/%s"},
	} {
		for _, asset := range []string{"poster.svg", "og.svg", "badge.svg"} {
			s.mux.HandleFunc("GET "+kind.prefix+"{id}/"+asset, s.shareHandler(kind.source, asset))
		}
	}
}

func (s *Server) shareHandler(source, asset string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if id == "" || strings.ContainsAny(id, "/?#") {
			http.NotFound(w, r)
			return
		}
		theme := r.URL.Query().Get("theme")
		if !render.ValidTheme(theme) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "theme must be dark or light"})
			return
		}

		// Fetch the document through the API itself.
		inner := httptest.NewRequest(http.MethodGet, fmt.Sprintf(source, id), nil)
		inner = inner.WithContext(r.Context())
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, inner)
		if rec.Code != http.StatusOK {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		doc, err := render.Decode(rec.Body.Bytes())
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "result cannot be rendered: " + err.Error()})
			return
		}

		o := render.Options{Theme: theme}
		var svg string
		switch asset {
		case "poster.svg":
			svg = sharePoster(doc, o)
		case "og.svg":
			svg = shareOG(doc, o)
		default:
			svg = shareBadge(doc)
		}

		h := w.Header()
		h.Set("Content-Type", "image/svg+xml; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-cache")
		if r.URL.Query().Get("download") == "1" {
			h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="brench-%s-%s"`, rptSafeName(id), asset))
		}
		_, _ = w.Write([]byte(svg))
	}
}

func sharePoster(d render.Doc, o render.Options) string {
	switch d.Kind {
	case render.KindComparison:
		return render.VsPoster(*d.Comparison, o)
	case render.KindLLM:
		return render.LLMPoster(*d.LLM, o)
	}
	return render.RunPoster(*d.Run, o)
}

func shareOG(d render.Doc, o render.Options) string {
	switch d.Kind {
	case render.KindComparison:
		return render.VsOG(*d.Comparison, o)
	case render.KindLLM:
		return render.LLMOG(*d.LLM, o)
	}
	return render.RunOG(*d.Run, o)
}

func shareBadge(d render.Doc) string {
	switch d.Kind {
	case render.KindComparison:
		return render.VsBadge(*d.Comparison)
	case render.KindLLM:
		return render.LLMBadge(*d.LLM)
	}
	return render.RunBadge(*d.Run)
}
