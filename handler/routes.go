package handler

import "github.com/gin-gonic/gin"

// RegisterRoutes attaches all HTTP routes to the engine.
func RegisterRoutes(r *gin.Engine) {
	r.GET("/health", Health)
}
