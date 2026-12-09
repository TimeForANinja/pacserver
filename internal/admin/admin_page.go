package admin

import (
	"bytes"
	"embed"
	"html/template"
)

//go:embed admin_page.html
//go:embed admin_login.html
var adminPageFS embed.FS

// PageInfo is the server context shown on the admin dashboard.
type PageInfo struct {
	PrometheusPath string
	StagingDir     string
	ProdDir        string
}

var adminPageTemplate = template.Must(template.New("admin_page.html").ParseFS(adminPageFS, "admin_page.html"))
var adminLoginTemplate = template.Must(template.New("admin_login.html").ParseFS(adminPageFS, "admin_login.html"))

func renderAdminPage(info PageInfo) (string, error) {
	var out bytes.Buffer
	if err := adminPageTemplate.Execute(&out, info); err != nil {
		return "", err
	}
	return out.String(), nil
}

func renderAdminLoginPage() (string, error) {
	var out bytes.Buffer
	if err := adminLoginTemplate.Execute(&out, nil); err != nil {
		return "", err
	}
	return out.String(), nil
}
