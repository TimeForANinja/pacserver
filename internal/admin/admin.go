package admin

import (
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
)

const adminSecretHeader = "X-Admin-Secret"
const adminSecretCookie = "pacserver_admin_secret"

// getPresentedSecret returns the secret sent via header or login cookie. The query
// string is deliberately not accepted because URLs end up in logs and browser history.
func getPresentedSecret(c *fiber.Ctx) string {
	if c == nil {
		return ""
	}

	if headerSecret := strings.TrimSpace(c.Get(adminSecretHeader)); headerSecret != "" {
		return headerSecret
	}

	return strings.TrimSpace(c.Cookies(adminSecretCookie))
}

func isAuthorized(secret string, c *fiber.Ctx) bool {
	return secret != "" && getPresentedSecret(c) == secret
}

// RegisterAdminReloadRoute registers the protected reload endpoint on the given router.
// The caller mounts the router under /admin so the route lives at POST /admin/reload.
func RegisterAdminReloadRoute(router fiber.Router, secret string, reload func() error) {
	if router == nil {
		return
	}

	// Keep the admin endpoint in one place so the auth rule and reload flow stay consistent.
	router.Post("/reload", func(c *fiber.Ctx) error {
		log.Infof("Admin reload requested from %s", c.IP())
		// Reject empty secrets up front so a misconfigured deployment cannot expose the route.
		if secret == "" {
			log.Warn("Admin reload rejected: admin secret is not configured")
			return fiber.ErrForbidden
		}
		// Require the caller to present the same shared secret as the server config.
		if !isAuthorized(secret, c) {
			log.Warnf("Admin reload rejected from %s: invalid secret", c.IP())
			return fiber.ErrForbidden
		}

		// Allow a registration-only route when the caller just wants the endpoint available.
		if reload == nil {
			return c.SendStatus(fiber.StatusNoContent)
		}

		// A rejected reload is an expected outcome (the server keeps serving the previous
		// data), so pass the reason back to the client instead of a generic 500.
		if err := reload(); err != nil {
			return fiber.NewError(fiber.StatusUnprocessableEntity, "reload rejected: "+err.Error())
		}

		log.Infof("Admin reload completed successfully from %s", c.IP())
		return c.SendStatus(fiber.StatusNoContent)
	})
}

// RegisterAdminUIRoute registers the protected admin web UI on the given router.
// The caller mounts the router under /admin so the UI lives at GET /admin.
func RegisterAdminUIRoute(router fiber.Router, secret string, metricsPath string) {
	if router == nil {
		return
	}

	// Keep the UI behind the same secret as the reload endpoint so both entry points share one gate.
	router.Get("/", func(c *fiber.Ctx) error {
		log.Infof("Admin UI requested from %s", c.IP())
		if secret == "" {
			log.Warn("Admin UI rejected: admin secret is not configured")
			return fiber.ErrForbidden
		}

		// If the caller has not provided the token yet, serve a tiny prompt instead of a hard 403.
		if !isAuthorized(secret, c) {
			log.Warnf("Admin UI login prompt shown to %s", c.IP())
			page, err := renderAdminLoginPage()
			if err != nil {
				log.Errorf("Failed to render admin login page: %v", err)
				return fiber.NewError(fiber.StatusInternalServerError, "failed to render admin page")
			}

			c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
			return c.SendString(page)
		}

		// Once the token is present, render the dashboard and let the page reuse that same secret for reload.
		log.Infof("Admin UI authenticated for %s", c.IP())
		page, err := renderAdminPage(metricsPath)
		if err != nil {
			log.Errorf("Failed to render admin page: %v", err)
			return fiber.NewError(fiber.StatusInternalServerError, "failed to render admin page")
		}

		c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
		return c.SendString(page)
	})
}

// RegisterAdminLoginRoute registers the client-side login endpoint for the admin UI.
// The caller mounts the router under /admin so the route lives at POST /admin/login.
func RegisterAdminLoginRoute(router fiber.Router, secret string) {
	if router == nil {
		return
	}

	// Keep login separate from the dashboard so the browser can cache the secret as a cookie.
	router.Post("/login", func(c *fiber.Ctx) error {
		log.Infof("Admin login requested from %s", c.IP())
		if secret == "" {
			log.Warn("Admin login rejected: admin secret is not configured")
			return fiber.ErrForbidden
		}
		if !isAuthorized(secret, c) {
			log.Warnf("Admin login rejected from %s: invalid secret", c.IP())
			return fiber.ErrForbidden
		}

		c.Cookie(&fiber.Cookie{
			Name:     adminSecretCookie,
			Value:    secret,
			Path:     "/",
			HTTPOnly: true,
			SameSite: "Lax",
		})

		log.Infof("Admin login completed successfully for %s", c.IP())
		return c.SendStatus(fiber.StatusNoContent)
	})
}

// TriggerAdminReload sends the reload request to a running server.
func TriggerAdminReload(port uint16, secret string) error {
	// Build the request exactly as the server expects it so the CLI stays tiny.
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/admin/reload", port), nil)
	if err != nil {
		log.Errorf("Admin reload request could not be created: %v\n%s", err, debug.Stack())
		return err
	}

	// Reuse the same shared-secret header that the server checks.
	req.Header.Set(adminSecretHeader, secret)

	// Keep the client simple and short-lived because this call is synchronous.
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		log.Errorf("Admin reload request failed to send: %v\n%s", err, debug.Stack())
		return err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	// Treat anything other than 204 as a failed reload and show the server's reason.
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("reload failed with status %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}

	return nil
}
