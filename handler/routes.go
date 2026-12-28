package handler

import "github.com/gin-gonic/gin"

// RegisterRoutes attaches all HTTP routes to the engine.
func RegisterRoutes(r *gin.Engine, links *LinkHandler, redirects *RedirectHandler) {
	r.GET("/health", Health)
	RegisterAPIRoutes(r.Group("/api"), links)
	r.GET("/:code", redirects.Redirect)
}

// RegisterAPIRoutes attaches the JSON link management and analytics routes to rg.
func RegisterAPIRoutes(rg *gin.RouterGroup, links *LinkHandler) {
	rg.POST("/links", links.Create)
	rg.GET("/links/:code", links.Get)
	rg.GET("/links/:code/stats", links.Stats)
	rg.DELETE("/links/:code", links.Delete)
}
