package openapi

import (
	"embed"
	"net/http"

	"github.com/gin-gonic/gin"
)

//go:embed spec/openapi.yaml
var specFS embed.FS

func Register(r gin.IRoutes) {
	r.GET("/openapi.yaml", func(c *gin.Context) {
		data, err := specFS.ReadFile("spec/openapi.yaml")
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.Data(http.StatusOK, "application/yaml", data)
	})
}
