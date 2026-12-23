package storage

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadIPMaps(t *testing.T) {
	dir := t.TempDir()
	data := "" +
		"# comment line\n" +
		"192.168.0.0,24,lan.pac, local network\n" +
		"\n" +
		"10.0.0.0,8,corp.pac\n"
	if err := os.WriteFile(filepath.Join(dir, "zones.csv"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}

	maps, problems, err := ReadIPMaps(os.DirFS(dir), "zones.csv")
	if err != nil {
		t.Fatalf("ReadIPMaps returned error: %v", err)
	}
	if problems != 0 {
		t.Fatalf("ReadIPMaps returned %d problems, want 0", problems)
	}
	if len(maps) != 2 {
		t.Fatalf("ReadIPMaps returned %d maps, want 2", len(maps))
	}
	if maps[0].Filename != "lan.pac" || maps[1].Filename != "corp.pac" {
		t.Fatalf("unexpected filenames: %#v", maps)
	}
}

func TestReadPACTemplates(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"pacs/one.pac":     "one",
		"pacs/sub/two.pac": "two",
	})

	templates, problems, err := ReadPACTemplates(os.DirFS(dir), "pacs")
	if err != nil {
		t.Fatalf("ReadPACTemplates returned error: %v", err)
	}
	if problems != 0 {
		t.Fatalf("ReadPACTemplates returned %d problems, want 0", problems)
	}
	names := make([]string, 0, len(templates))
	for _, tpl := range templates {
		names = append(names, tpl.Filename)
	}
	if strings.Join(names, ",") != "one.pac,sub/two.pac" {
		t.Fatalf("ReadPACTemplates names = %v, want [one.pac sub/two.pac]", names)
	}

	if _, _, err := ReadPACTemplates(os.DirFS(dir), "missing"); err == nil {
		t.Fatal("ReadPACTemplates on a missing directory must return an error")
	}
}

func TestReadRoutes(t *testing.T) {
	dir := t.TempDir()
	// Comment lines, blank lines and rows with and without the comment column must mix freely.
	data := "" +
		"# my routes\n" +
		"wpad.dat, wpad.dat, WPAD discovery\n" +
		"\n" +
		"// team routes\n" +
		"/Team/Proxy.pac/, other\\team.pac\n" +
		"only-one-field\n" +
		"empty-pac, \n" +
		"/, root.pac\n" +
		"bad, \"quote\n" +
		"last.pac, last.pac\n"
	if err := os.WriteFile(filepath.Join(dir, "routes.csv"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}

	routes, problems, err := ReadRoutes(os.DirFS(dir), "routes.csv")
	if err != nil {
		t.Fatalf("ReadRoutes returned error: %v", err)
	}
	if problems != 4 {
		t.Fatalf("ReadRoutes returned %d problems, want 4", problems)
	}

	got := make([]string, 0, len(routes))
	for _, r := range routes {
		got = append(got, r.Route+"="+r.Filename)
	}
	want := []string{"/wpad.dat=wpad.dat", "/team/proxy.pac=other/team.pac", "/last.pac=last.pac"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ReadRoutes = %v, want %v", got, want)
	}
	if routes[0].Comment != "WPAD discovery" {
		t.Fatalf("ReadRoutes comment = %q, want %q", routes[0].Comment, "WPAD discovery")
	}
}

func TestReadIPMapsDropsDuplicateZones(t *testing.T) {
	dir := t.TempDir()
	data := "10.0.0.0,8,first.pac\n192.168.0.0,16,lan.pac\n10.0.0.0,8,second.pac\n"
	if err := os.WriteFile(filepath.Join(dir, "zones.csv"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}

	maps, problems, err := ReadIPMaps(os.DirFS(dir), "zones.csv")
	if err != nil {
		t.Fatalf("ReadIPMaps returned error: %v", err)
	}
	// Duplicates are warnings only.
	if problems != 0 {
		t.Fatalf("ReadIPMaps returned %d problems, want 0", problems)
	}
	if len(maps) != 2 || maps[0].Filename != "lan.pac" || maps[1].Filename != "second.pac" {
		t.Fatalf("ReadIPMaps = %#v, want lan.pac and the later second.pac", maps)
	}
}

// --- staging / prod promotion ---

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// validData is a complete data directory: a zone, a route and the default PAC.
func validData(lanPAC string) map[string]string {
	return map[string]string{
		"zones.csv":        "192.168.0.0,24,pacs/lan.pac\n",
		"routes.csv":       "wpad.dat, pacs/lan.pac\n",
		"pacs/default.pac": "DEFAULT {{ .Contact }}",
		"pacs/lan.pac":     lanPAC,
	}
}

func newTestStorage(t *testing.T) StorageConfig {
	t.Helper()
	resetTestCache(t)
	root := t.TempDir()
	return StorageConfig{
		StagingDir:     filepath.Join(root, "staging"),
		ProdDir:        filepath.Join(root, "prod"),
		IPMapFile:      "zones.csv",
		RouteMapFile:   "routes.csv",
		DefaultPACFile: "pacs/default.pac",
		ContactInfo:    "Help Desk",
	}
}

func servedLAN(t *testing.T) string {
	t.Helper()
	entry, _ := FindInLUT(netip.MustParsePrefix("192.168.0.1/32"))
	if entry == nil {
		t.Fatal("FindInLUT returned nil entry")
	}
	return entry.Variant
}

func readProdLAN(t *testing.T, cfg StorageConfig) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(cfg.ProdDir, "pacs", "lan.pac"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestStartupRollsStagingToProd(t *testing.T) {
	cfg := newTestStorage(t)
	writeFiles(t, cfg.StagingDir, validData("LAN v1 {{ .Contact }}"))

	if err := Startup(cfg); err != nil {
		t.Fatalf("Startup returned error: %v", err)
	}
	if got := servedLAN(t); got != "LAN v1 Help Desk" {
		t.Fatalf("served %q, want the rendered staging PAC", got)
	}
	if route := FindRoute("/WPAD.dat/"); route == nil || route.PAC.Filename != "pacs/lan.pac" {
		t.Fatalf("FindRoute returned wrong entry: %#v", route)
	}
	if entry, _ := FindInLUT(netip.Prefix{}); entry == nil || entry.PAC.Filename != "pacs/default.pac" {
		t.Fatalf("invalid network must get the default PAC, got %#v", entry)
	}
	if got := readProdLAN(t, cfg); got != "LAN v1 {{ .Contact }}" {
		t.Fatalf("prod lan.pac = %q, want the staging copy", got)
	}
	if StagingRejected() {
		t.Fatal("StagingRejected must be false after a successful startup")
	}
	for _, leftover := range []string{cfg.ProdDir + ".tmp", cfg.ProdDir + ".old"} {
		if _, err := os.Stat(leftover); err == nil {
			t.Fatalf("%s must not be left behind", leftover)
		}
	}
}

func TestNestedMapFilesAndRootPACs(t *testing.T) {
	cfg := newTestStorage(t)
	cfg.IPMapFile = "maps/zones.csv"
	cfg.RouteMapFile = "maps/routes.csv"
	cfg.DefaultPACFile = "default.pac"
	writeFiles(t, cfg.StagingDir, map[string]string{
		"maps/zones.csv":  "192.168.0.0,24,lan.pac\n",
		"maps/routes.csv": "wpad.dat, sub/wpad.dat\n",
		"default.pac":     "default",
		"lan.pac":         "LAN",
		"sub/wpad.dat":    "WPAD",
	})
	if err := Startup(cfg); err != nil {
		t.Fatal(err)
	}
	if got := servedLAN(t); got != "LAN" {
		t.Fatalf("served %q, want LAN", got)
	}
	if route := FindRoute("/wpad.dat"); route == nil || route.Variant != "WPAD" {
		t.Fatalf("route = %#v, want WPAD", route)
	}
	if err := Validate(cfg, cfg.ProdDir, "prod"); err != nil {
		t.Fatalf("promoted data invalid: %v", err)
	}
	writeFiles(t, cfg.StagingDir, map[string]string{"maps/routes.csv": "wpad.dat, maps/zones.csv\n"})
	if err := Validate(cfg, cfg.StagingDir, "staging"); err == nil {
		t.Fatal("map files must not be accepted as PAC templates")
	}
}

func TestReloadRejectsBrokenStaging(t *testing.T) {
	cfg := newTestStorage(t)
	writeFiles(t, cfg.StagingDir, validData("LAN v1"))
	if err := Startup(cfg); err != nil {
		t.Fatal(err)
	}

	// Break staging: a typo in a zone line and a newer lan.pac.
	writeFiles(t, cfg.StagingDir, map[string]string{
		"zones.csv":    "192.168.0.0,24x,pacs/lan.pac\n",
		"pacs/lan.pac": "LAN v2",
	})
	if err := Reload(cfg); err == nil {
		t.Fatal("Reload must reject a staging with problems")
	}
	if got := servedLAN(t); got != "LAN v1" {
		t.Fatalf("served %q after a rejected reload, want the previous data", got)
	}
	if got := readProdLAN(t, cfg); got != "LAN v1" {
		t.Fatalf("prod lan.pac = %q after a rejected reload, want it untouched", got)
	}
	if !StagingRejected() {
		t.Fatal("StagingRejected must be set after a rejected reload")
	}

	// Fixing staging rolls it through.
	writeFiles(t, cfg.StagingDir, map[string]string{"zones.csv": "192.168.0.0,24,pacs/lan.pac\n"})
	if err := Reload(cfg); err != nil {
		t.Fatalf("Reload returned error: %v", err)
	}
	if got := servedLAN(t); got != "LAN v2" {
		t.Fatalf("served %q, want the fixed staging data", got)
	}
	if StagingRejected() {
		t.Fatal("StagingRejected must be cleared by a successful reload")
	}
}

func TestReloadRejectsMissingPAC(t *testing.T) {
	cfg := newTestStorage(t)
	writeFiles(t, cfg.StagingDir, validData("LAN v1"))
	if err := Startup(cfg); err != nil {
		t.Fatal(err)
	}

	// A deleted PAC that is still referenced must not be served from an old copy.
	if err := os.Remove(filepath.Join(cfg.StagingDir, "pacs", "lan.pac")); err != nil {
		t.Fatal(err)
	}
	if err := Reload(cfg); err == nil {
		t.Fatal("Reload must reject a staging that references a missing PAC")
	}

	// With ignoreMinors the zone is skipped and its clients fall back to the default PAC.
	cfg.IgnoreMinors = true
	if err := Reload(cfg); err != nil {
		t.Fatalf("Reload with IgnoreMinors returned error: %v", err)
	}
	if got := servedLAN(t); got != "DEFAULT Help Desk" {
		t.Fatalf("served %q, want the default PAC", got)
	}
}

func TestStartupFallsBackToProd(t *testing.T) {
	cfg := newTestStorage(t)
	writeFiles(t, cfg.StagingDir, validData("LAN v1"))
	if err := Startup(cfg); err != nil {
		t.Fatal(err)
	}

	// Simulate an operator breaking staging and the host rebooting before any reload.
	resetTestCache(t)
	if err := os.Remove(filepath.Join(cfg.StagingDir, "zones.csv")); err != nil {
		t.Fatal(err)
	}
	if err := Startup(cfg); err != nil {
		t.Fatalf("Startup must fall back to prod, got: %v", err)
	}
	if got := servedLAN(t); got != "LAN v1" {
		t.Fatalf("served %q, want the prod data", got)
	}
	if !StagingRejected() {
		t.Fatal("StagingRejected must be set when serving the prod fallback")
	}
}

func TestStartupFailsWithoutAnyValidData(t *testing.T) {
	cfg := newTestStorage(t)
	writeFiles(t, cfg.StagingDir, map[string]string{"zones.csv": "broken"})

	if err := Startup(cfg); err == nil {
		t.Fatal("Startup must fail when neither staging nor prod is valid")
	}
}

func TestStartupRestoresInterruptedSwap(t *testing.T) {
	cfg := newTestStorage(t)
	// A crash between the two renames leaves only prod.old behind.
	writeFiles(t, cfg.ProdDir+".old", validData("LAN old"))

	if err := Startup(cfg); err != nil {
		t.Fatalf("Startup returned error: %v", err)
	}
	if got := servedLAN(t); got != "LAN old" {
		t.Fatalf("served %q, want the restored prod data", got)
	}
}

func TestValidateDoesNotTouchProd(t *testing.T) {
	cfg := newTestStorage(t)
	writeFiles(t, cfg.StagingDir, validData("LAN v1"))

	if err := Validate(cfg, cfg.StagingDir, "staging"); err != nil {
		t.Fatalf("Validate returned error: %v", err)
	}
	if _, err := os.Stat(cfg.ProdDir); err == nil {
		t.Fatal("Validate must not create prod")
	}
	if active.Load() != nil {
		t.Fatal("Validate must not activate anything")
	}
	if err := Validate(cfg, cfg.ProdDir, "prod"); err == nil {
		t.Fatal("Validate of a missing prod must fail")
	}
}
