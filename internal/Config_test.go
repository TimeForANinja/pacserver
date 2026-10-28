package internal

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAdminACLsConfig(t *testing.T) {
	t.Run("unmarshals a list of networks", func(t *testing.T) {
		path := writeTempConfig(t, "adminACLs:\n  - \"192.0.2.0/24\"\n  - \"10.0.0.0/8\"\n")
		conf, err := loadConfigWithViper(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(conf.AdminACLs) != 2 || conf.AdminACLs[0] != "192.0.2.0/24" || conf.AdminACLs[1] != "10.0.0.0/8" {
			t.Fatalf("adminACLs = %v, want [192.0.2.0/24 10.0.0.0/8]", conf.AdminACLs)
		}
	})

	t.Run("defaults to loopback when omitted", func(t *testing.T) {
		path := writeTempConfig(t, "")
		conf, err := loadConfigWithViper(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(conf.AdminACLs) != 1 || conf.AdminACLs[0] != "127.0.0.1/32" {
			t.Fatalf("adminACLs = %v, want [127.0.0.1/32]", conf.AdminACLs)
		}
	})

	t.Run("converts a legacy scalar value to a one-entry list", func(t *testing.T) {
		path := writeTempConfig(t, "adminACLs: \"127.0.0.1/32\"\n")
		conf, err := loadConfigWithViper(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(conf.AdminACLs) != 1 || conf.AdminACLs[0] != "127.0.0.1/32" {
			t.Fatalf("adminACLs = %v, want [127.0.0.1/32]", conf.AdminACLs)
		}
	})

	t.Run("splits a legacy comma-separated string", func(t *testing.T) {
		path := writeTempConfig(t, "adminACLs: \"192.0.2.0/24,10.0.0.0/8\"\n")
		conf, err := loadConfigWithViper(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(conf.AdminACLs) != 2 || conf.AdminACLs[0] != "192.0.2.0/24" || conf.AdminACLs[1] != "10.0.0.0/8" {
			t.Fatalf("adminACLs = %v, want [192.0.2.0/24 10.0.0.0/8]", conf.AdminACLs)
		}
	})
}

func TestDataDirConfig(t *testing.T) {
	base := "adminSecret: \"s\"\n"

	t.Run("defaults and normalizes the data layout", func(t *testing.T) {
		path := writeTempConfig(t, base+"pacRoot: \"./pacs/\"\nipMapFile: 'net\\zones.csv'\n")
		conf, err := loadConfigWithViper(path)
		if err != nil {
			t.Fatal(err)
		}
		if conf.StagingDir != "data/staging" || conf.ProdDir != "data/prod" {
			t.Fatalf("dirs = %q, %q, want the data/staging and data/prod defaults", conf.StagingDir, conf.ProdDir)
		}
		if conf.PACRoot != "pacs" || conf.DefaultPACFile != "pacs/default.pac" || conf.IPMapFile != "net/zones.csv" {
			t.Fatalf("inputs = %q, %q, %q, want clean slash paths", conf.PACRoot, conf.DefaultPACFile, conf.IPMapFile)
		}
		if err := validateDataDirs(conf); err != nil {
			t.Fatalf("validateDataDirs returned error: %v", err)
		}
	})

	for name, extra := range map[string]string{
		"same directories":        "stagingDir: \"data\"\nprodDir: \"data/\"\n",
		"prod inside staging":     "stagingDir: \"data\"\nprodDir: \"data/prod\"\n",
		"staging inside prod":     "stagingDir: \"data/prod/staging\"\nprodDir: \"data/prod\"\n",
		"input escapes the dir":   "ipMapFile: \"../zones.csv\"\n",
		"absolute input path":     "routeMapFile: \"/etc/routes.csv\"\n",
		"input is the dir itself": "pacRoot: \".\"\n",
		"empty prod directory":    "prodDir: \" \"\n",
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			conf, err := loadConfigWithViper(writeTempConfig(t, base+extra))
			if err != nil {
				t.Fatal(err)
			}
			if err := validateDataDirs(conf); err == nil {
				t.Fatalf("validateDataDirs accepted %+v", conf)
			}
		})
	}
}
