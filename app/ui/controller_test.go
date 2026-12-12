package ui

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestServesEmbeddedAssets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	Register(r)

	cases := []struct {
		path, contentType, contains string
	}{
		{"/", "text/html", `src="/ui/app.js"`},
		{"/ui/app.js", "text/javascript", "conditionToJSON"},
		{"/ui/app.css", "text/css", ".group"},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d", tc.path, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, tc.contentType) {
			t.Fatalf("%s: content type %q", tc.path, ct)
		}
		if !strings.Contains(w.Body.String(), tc.contains) {
			t.Fatalf("%s: body missing %q", tc.path, tc.contains)
		}
	}
}

// The UI must work offline: no stylesheets, scripts or fonts from a CDN.
func TestNoExternalAssets(t *testing.T) {
	external := regexp.MustCompile(`(?i)(src|href)\s*=\s*["']?(https?:)?//|@import|url\(\s*["']?(https?:)?//`)
	for _, name := range []string{"static/index.html", "static/app.js", "static/app.css"} {
		body, err := staticFiles.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if loc := external.FindIndex(body); loc != nil {
			t.Fatalf("%s references an external asset near %q", name, body[loc[0]:min(len(body), loc[1]+40)])
		}
	}
}
