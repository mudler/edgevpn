package reactui

import (
	"io/fs"
	"strings"
	"testing"
)

// TestIndexReferencesAbsoluteAssets guards the Vite `base` setting. With a
// relative base ('./') the index emits "./assets/index-<hash>.js", which a
// browser sitting on /app/nodes resolves to /app/assets/index-<hash>.js. That
// path is swallowed by the /app/* SPA route and answered with index.html as
// text/html, so the module is rejected and the page renders blank, a failure
// invisible to every handler-level test in package api.
func TestIndexReferencesAbsoluteAssets(t *testing.T) {
	ui, err := FS()
	if err != nil {
		t.Fatalf("FS: %v", err)
	}
	index, err := fs.ReadFile(ui, "index.html")
	if err != nil {
		t.Skip("no built index embedded; run 'make react-ui-force' first")
	}
	body := string(index)
	if !strings.Contains(body, `"/assets/`) {
		t.Fatalf("index.html has no absolute /assets/ reference:\n%s", body)
	}
	if strings.Contains(body, `"./assets/`) {
		t.Fatal(`index.html uses a relative "./assets/" base; deep links will serve HTML for the JS module`)
	}
}
