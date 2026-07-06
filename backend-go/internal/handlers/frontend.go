package handlers

import (
	"embed"
	"html"
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func ServeFrontend(r *gin.Engine, frontendFS embed.FS, webUITitle string) {
	distFS, err := fs.Sub(frontendFS, "frontend/dist")
	if err != nil {
		r.GET("/", func(c *gin.Context) {
			c.Data(503, "text/html; charset=utf-8", []byte(getErrorPage()))
		})
		return
	}

	r.StaticFS("/assets", http.FS(distFS))

	r.GET("/", func(c *gin.Context) {
		indexContent, err := fs.ReadFile(distFS, "index.html")
		if err != nil {
			c.Data(503, "text/html; charset=utf-8", []byte(getErrorPage()))
			return
		}
		indexContent = withWebUITitle(indexContent, webUITitle)
		c.Data(200, "text/html; charset=utf-8", indexContent)
	})

	r.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path

		if isAPIPath(path) {
			c.JSON(http.StatusNotFound, gin.H{
				"error":   "API endpoint not found",
				"path":    path,
				"message": "Requested API endpoint does not exist",
			})
			return
		}

		if len(path) > 0 && path[0] == '/' {
			path = path[1:]
		}

		fileContent, err := fs.ReadFile(distFS, path)
		if err == nil {
			contentType := getContentType(path)
			c.Data(200, contentType, fileContent)
			return
		}

		indexContent, err := fs.ReadFile(distFS, "index.html")
		if err != nil {
			c.Data(503, "text/html; charset=utf-8", []byte(getErrorPage()))
			return
		}
		indexContent = withWebUITitle(indexContent, webUITitle)
		c.Data(200, "text/html; charset=utf-8", indexContent)
	})
}

func withWebUITitle(indexContent []byte, webUITitle string) []byte {
	webUITitle = strings.TrimSpace(webUITitle)
	if webUITitle == "" {
		webUITitle = "CC-Bridge"
	}

	content := string(indexContent)
	start := strings.Index(content, "<title>")
	end := strings.Index(content, "</title>")
	if start == -1 || end == -1 || end < start {
		return indexContent
	}

	titleStart := start + len("<title>")
	return []byte(content[:titleStart] + html.EscapeString(webUITitle) + content[end:])
}

func isAPIPath(path string) bool {
	apiPrefixes := []string{
		"/v1/",      // CC-Bridge API v1
		"/v1beta/",  // Gemini-compatible API base path
		"/v1alpha/", // Gemini-compatible API base path (future/compat)
		"/api/",
		"/admin/",
	}

	for _, prefix := range apiPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}

	return false
}

func getContentType(path string) string {
	if len(path) == 0 {
		return "text/html; charset=utf-8"
	}

	ext := ""
	for i := len(path) - 1; i >= 0 && path[i] != '/'; i-- {
		if path[i] == '.' {
			ext = path[i:]
			break
		}
	}

	switch ext {
	case ".html":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "application/javascript; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	case ".ico":
		return "image/x-icon"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	case ".eot":
		return "application/vnd.ms-fontobject"
	default:
		return "application/octet-stream"
	}
}

func getErrorPage() string {
	return `<!DOCTYPE html>
<html>
<head>
  <title>Claude Proxy - Configuration Error</title>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <style>
    body { font-family: system-ui; padding: 40px; background: #f5f5f5; }
    .error { max-width: 600px; margin: 0 auto; background: white; padding: 40px; border-radius: 8px; }
    h1 { color: #dc3545; }
    code { background: #f8f9fa; padding: 2px 6px; border-radius: 3px; }
    pre { background: #f8f9fa; padding: 16px; border-radius: 4px; overflow-x: auto; }
  </style>
</head>
<body>
  <div class="error">
    <h1>❌ Frontend assets not found</h1>
    <p>The frontend build files could not be found. Try one of these options:</p>
    <h3>Option 1: rebuild the app (recommended)</h3>
    <pre>./build.sh</pre>
    <h3>Option 2: disable the web UI</h3>
    <p>Set this in <code>.env</code>: <code>ENABLE_WEB_UI=false</code></p>
    <p>Then use the API endpoint directly: <code>/v1/messages</code></p>
  </div>
</body>
</html>`
}
