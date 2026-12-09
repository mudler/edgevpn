package api

import (
	"go/build"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/labstack/echo/v5"
)

// testAsset is a content-hashed asset name in the shape Vite emits.
const testAsset = "index-AbC123.js"

// testUI is a small stand-in for the built React bundle, so these tests do
// not depend on running the npm build.
func testUI() fstest.MapFS {
	return fstest.MapFS{
		"index.html":          {Data: []byte(`<!doctype html><script type="module" src="/assets/` + testAsset + `"></script>`)},
		"assets/" + testAsset: {Data: []byte("console.log('ui')")},
		"favicon.svg":         {Data: []byte("<svg/>")},
	}
}

func newUIEcho(t *testing.T) *echo.Echo {
	t.Helper()
	ec := echo.New()
	if err := registerUI(ec, testUI()); err != nil {
		t.Fatalf("registerUI: %v", err)
	}
	return ec
}

func TestWithoutUIThereAreNoDashboardRoutes(t *testing.T) {
	ec := echo.New()
	if err := registerUI(ec, nil); err != nil {
		t.Fatalf("registerUI: %v", err)
	}
	for _, p := range []string{"/", "/app", "/app/nodes", "/assets/" + testAsset, "/favicon.svg"} {
		rec := httptest.NewRecorder()
		ec.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s without a UI got %d, want 404", p, rec.Code)
		}
	}
}

func TestUseUISetsTheFilesystemTheAPIServes(t *testing.T) {
	t.Cleanup(func() { UseUI(nil) })
	if currentUI() != nil {
		t.Fatal("a UI is configured before UseUI was called")
	}
	UseUI(testUI())
	if currentUI() == nil {
		t.Fatal("UseUI did not make the filesystem available")
	}
}

// TestPackageDoesNotImportTheEmbeddedUI keeps `api` importable by programs
// that only need the JSON API. The embedded bundle lives in api/react-ui and
// only exists after the npm build, so importing it here would stop every
// consumer of this module from compiling.
func TestPackageDoesNotImportTheEmbeddedUI(t *testing.T) {
	pkg, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatalf("ImportDir: %v", err)
	}
	for _, imp := range pkg.Imports {
		if imp == "github.com/mudler/edgevpn/api/react-ui" {
			t.Fatalf("package api imports %s", imp)
		}
	}
	if len(pkg.EmbedPatterns) != 0 {
		t.Fatalf("package api embeds files: %v", pkg.EmbedPatterns)
	}
}

func TestRootRedirectsToApp(t *testing.T) {
	ec := newUIEcho(t)
	rec := httptest.NewRecorder()
	ec.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("got %d, want 301", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "/app" {
		t.Fatalf("Location = %q, want /app", got)
	}
}

func TestAppServesIndexWithNoCache(t *testing.T) {
	ec := newUIEcho(t)
	rec := httptest.NewRecorder()
	ec.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", cc)
	}
}

func TestDeepLinkServesIndex(t *testing.T) {
	ec := newUIEcho(t)
	rec := httptest.NewRecorder()
	ec.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/nodes", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("deep link got %d, want 200", rec.Code)
	}
}

func TestMissingAssetReturns404(t *testing.T) {
	ec := newUIEcho(t)
	rec := httptest.NewRecorder()
	ec.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/does-not-exist.js", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset got %d, want 404", rec.Code)
	}
}

func TestAssetIsImmutablyCached(t *testing.T) {
	ec := newUIEcho(t)
	rec := httptest.NewRecorder()
	ec.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/"+testAsset, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("asset %s got %d, want 200", testAsset, rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != immutableAssetCacheControl {
		t.Fatalf("Cache-Control = %q, want %q", cc, immutableAssetCacheControl)
	}
}

func TestUnknownAPIPathReturnsJSONNotIndex(t *testing.T) {
	ec := newUIEcho(t)
	req := httptest.NewRequest(http.MethodGet, "/api/nope", nil)
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	ec.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("got %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct == "text/html; charset=utf-8" {
		t.Fatal("API 404 was swallowed by the SPA fallback")
	}
}

// TestUnknownAPIPathWithHTMLAcceptStillReturnsJSON exercises the path-prefix
// guard specifically. TestUnknownAPIPathReturnsJSONNotIndex sends
// Accept: application/json, which the Accept guard alone already rejects, so
// it would pass even if the /api prefix check were deleted. Browsers, proxies
// and fetch() calls that inherit the document's Accept header all send
// text/html; if the fallback fired for those, an API 404 would come back as a
// 200 HTML page and the frontend's get() helper — which assumes any 2xx body
// is JSON — would raise a confusing SyntaxError instead of a clean error.
func TestUnknownAPIPathWithHTMLAcceptStillReturnsJSON(t *testing.T) {
	for _, path := range []string{"/api/nope", "/api/nested/nope", "/debug/nope"} {
		t.Run(path, func(t *testing.T) {
			ec := newUIEcho(t)
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
			rec := httptest.NewRecorder()
			ec.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("got %d, want 404", rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); ct == "text/html; charset=utf-8" {
				t.Fatalf("404 for %s was swallowed by the SPA fallback", path)
			}
		})
	}
}

// TestUnnormalisedAPIPathReturnsJSON covers request paths that only reach the
// API after normalisation. curl and browsers collapse "." and ".." before
// sending, and our own client uses hard-coded absolute paths, so these are not
// reachable from the app itself — but a reverse proxy that does not normalise
// slashes makes "//api/..." reachable, and serving HTML where the caller
// expects JSON is precisely what this guard exists to prevent.
func TestUnnormalisedAPIPathReturnsJSON(t *testing.T) {
	for _, path := range []string{
		"//api/nope",
		"/./api/nope",
		"/app/../api/nope",
		"//debug/nope",
	} {
		t.Run(path, func(t *testing.T) {
			ec := newUIEcho(t)
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Accept", "text/html,application/xhtml+xml")
			rec := httptest.NewRecorder()
			ec.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("got %d, want 404", rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); ct == "text/html; charset=utf-8" {
				t.Fatalf("404 for %s was swallowed by the SPA fallback", path)
			}
		})
	}
}

// TestAPILookalikePathIsStillServed is the opposite-direction guard: a plain
// prefix test would deny the index to any path merely starting with the letters
// "/api", so a client route under a name like "apiary" would wrongly 404. The
// check must be segment-aware. These go through the /app/* route because that
// is the only way into serveIndex now that the error-handler fallback is gone.
func TestAPILookalikePathIsStillServed(t *testing.T) {
	for _, path := range []string{"/app/../apiary/nope", "/app/../apis", "/app/debugger/x"} {
		t.Run(path, func(t *testing.T) {
			ec := newUIEcho(t)
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Accept", "text/html,application/xhtml+xml")
			rec := httptest.NewRecorder()
			ec.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("got %d, want 200", rec.Code)
			}
		})
	}
}

// TestOldUIPathsReturn404 pins the removal of the error-handler SPA fallback.
// It used to answer any GET with Accept: text/html, which meant the previous
// Alpine UI's own URLs kept returning 200 — with the React index as the body.
// A stale bookmark or a cached page would then boot the app at a path the
// /app basename cannot route, and the user would see react-router's raw
// "Unexpected Application Error! 404 Not Found" rather than a clean 404.
func TestOldUIPathsReturn404(t *testing.T) {
	for _, path := range []string{"/index.html", "/js/alpine.min.js", "/some/client/route"} {
		t.Run(path, func(t *testing.T) {
			ec := newUIEcho(t)
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Accept", "text/html,application/xhtml+xml")
			rec := httptest.NewRecorder()
			ec.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("got %d, want 404", rec.Code)
			}
		})
	}
}
