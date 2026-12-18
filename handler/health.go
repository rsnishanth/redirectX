package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Health is a liveness check.
func Health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
