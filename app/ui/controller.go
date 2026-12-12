package ui

import (
	"embed"
	"net/http"

	"github.com/gin-gonic/gin"
)

//go:embed static/index.html static/app.js static/app.css
var staticFiles embed.FS

func Register(r *gin.Engine) {
	r.GET("/", serve("static/index.html", "text/html; charset=utf-8"))
	r.GET("/ui/app.js", serve("static/app.js", "text/javascript; charset=utf-8"))
	r.GET("/ui/app.css", serve("static/app.css", "text/css; charset=utf-8"))
}

func serve(name, contentType string) gin.HandlerFunc {
	body, err := staticFiles.ReadFile(name)
	if err != nil {
		panic("ui: missing embedded asset " + name)
	}
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, contentType, body)
	}
}
