package app

import (
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

func (app *App) searchEnabled(c *gin.Context) bool {
	c.Header("Cache-Control", "private, no-cache")
	return c.GetBool("hws") && app.search.Enabled(userID(c))
}

// The tablet sends a bare generation; HTTP caches may quote it or use a
// weak validator. Only a single generation can also serve as a delta cursor.
func generationTag(tag string) string {
	tag = strings.TrimPrefix(strings.TrimSpace(tag), "W/")
	if len(tag) >= 2 && tag[0] == '"' && tag[len(tag)-1] == '"' {
		return tag[1 : len(tag)-1]
	}
	return tag
}

func notModified(c *gin.Context, generation int64) bool {
	tag := strconv.FormatInt(generation, 10)
	c.Header("ETag", `"`+tag+`"`)
	for _, validator := range strings.Split(c.GetHeader("If-None-Match"), ",") {
		if strings.TrimSpace(validator) == "*" || generationTag(validator) == tag {
			c.Status(http.StatusNotModified)
			return true
		}
	}
	return false
}

func (app *App) searchDelta(c *gin.Context) {
	if version := c.GetHeader("rm-expect-version"); version != "" && version != "2" {
		c.AbortWithStatus(http.StatusNotAcceptable)
		return
	}
	since, err := strconv.ParseInt(generationTag(c.GetHeader("If-None-Match")), 10, 64)
	if err != nil || since < 0 {
		since = 0
	}
	generation, changed, err := app.search.Delta(userID(c), since)
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	if !notModified(c, generation) {
		c.JSON(http.StatusOK, gin.H{"version": 2, "generation": generation, "latest": true, "changed": changed})
	}
}

func (app *App) searchPage(c *gin.Context) {
	data, generation, err := app.search.Page(userID(c), c.Param("entryId"), c.Param("pageId"))
	if errors.Is(err, os.ErrNotExist) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	if !notModified(c, generation) {
		c.Data(http.StatusOK, "application/json", data)
	}
}
