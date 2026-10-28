package internal

import (
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/viper"
	"github.com/timeforaninja/pacserver/internal/storage"
	"github.com/timeforaninja/pacserver/pkg/acl"
	"github.com/timeforaninja/pacserver/pkg/utils"
)

type Config struct {
	StagingDir        string   `mapstructure:"stagingDir"`
	ProdDir           string   `mapstructure:"prodDir"`
	IPMapFile         string   `mapstructure:"ipMapFile"`
	RouteMapFile      string   `mapstructure:"routeMapFile"`
	PACRoot           string   `mapstructure:"pacRoot"`
	DefaultPACFile    string   `mapstructure:"defaultPACFile"`
	ContactInfo       string   `mapstructure:"contactInfo"`
	AccessLogFile     string   `mapstructure:"accessLogFile"`
	EventLogFile      string   `mapstructure:"eventLogFile"`
	Port              uint16   `mapstructure:"port"`
	AdminACLs         []string `mapstructure:"adminACLs"`
	AdminSecret       string   `mapstructure:"adminSecret"`
	PrometheusEnabled bool     `mapstructure:"prometheusEnabled"`
	PrometheusPath    string   `mapstructure:"prometheusPath"`
	IgnoreMinors      bool     `mapstructure:"ignoreMinors"`
	Loglevel          string   `mapstructure:"loglevel"`
}

var confStorage *Config

// LoadConfig reads, validates, and stores the active application configuration.
func LoadConfig(filename string) error {
	// Load into a temporary config first so validation can reject bad input before it goes live.
	newConf, err := loadConfigWithViper(filename)
	if err != nil {
		return err
	}

	err = validateConfig(newConf)
	if err != nil {
		return err
	}

	// assign the new config to the global config
	// in case we ever start using hot-reload of the config
	// this will ensure we don't load a broken one
	confStorage = newConf
	return nil
}

func loadConfigWithViper(filename string) (*Config, error) {
	// Set the defaults here so the YAML file only needs to override the values it cares about.
	v := viper.New()
	v.SetConfigFile(filename)
	v.SetConfigType("yaml")
	v.SetDefault("stagingDir", "data/staging")
	v.SetDefault("prodDir", "data/prod")
	v.SetDefault("ipMapFile", "zones.csv")
	v.SetDefault("routeMapFile", "routes.csv")
	v.SetDefault("pacRoot", "pacs")
	v.SetDefault("contactInfo", "Your Help Desk")
	v.SetDefault("accessLogFile", "access.log")
	v.SetDefault("eventLogFile", "event.log")
	v.SetDefault("port", uint16(8080))
	v.SetDefault("adminACLs", []string{"127.0.0.1/32"})
	v.SetDefault("adminSecret", "")
	v.SetDefault("prometheusEnabled", false)
	v.SetDefault("prometheusPath", "/metrics")
	v.SetDefault("ignoreMinors", false)
	v.SetDefault("loglevel", "INFO")

	if err := v.ReadInConfig(); err != nil {
		return nil, err
	}

	newConf := &Config{}
	if err := v.Unmarshal(newConf); err != nil {
		return nil, err
	}

	// Derive the special PAC file paths from the root unless the config already provided them.
	if newConf.DefaultPACFile == "" {
		newConf.DefaultPACFile = path.Join(newConf.PACRoot, "default.pac")
	}
	// The data inputs are read through an fs.FS, which wants clean slash-separated paths.
	for _, p := range []*string{&newConf.IPMapFile, &newConf.RouteMapFile, &newConf.PACRoot, &newConf.DefaultPACFile} {
		*p = utils.NormalizePath(*p)
	}

	return newConf, nil
}

func validateConfig(conf *Config) error {
	if conf == nil {
		return fmt.Errorf("config must not be nil")
	}

	// Keep the contact info printable because it is injected into generated PAC content.
	contactRegex := regexp.MustCompile(`^[\w\s\-.,@() ]+$`)
	if !contactRegex.MatchString(conf.ContactInfo) {
		return fmt.Errorf("contact info contains invalid characters")
	}

	err := utils.ValidateLogLevel(conf.Loglevel)
	if err != nil {
		return err
	}

	if strings.TrimSpace(conf.AdminSecret) == "" {
		return fmt.Errorf("admin secret must be configured")
	}
	if conf.Port == 0 {
		return fmt.Errorf("port must be configured")
	}
	if _, err := acl.Parse(conf.AdminACLs); err != nil {
		return fmt.Errorf("invalid admin ACLs: %w", err)
	}

	// The data files themselves are not checked here: a missing or broken staging
	// must not stop startup, which then falls back to prod.
	return validateDataDirs(conf)
}

// validateDataDirs checks the staging/prod layout: two separate directories and
// input paths that stay inside them.
func validateDataDirs(conf *Config) error {
	if strings.TrimSpace(conf.StagingDir) == "" || strings.TrimSpace(conf.ProdDir) == "" {
		return fmt.Errorf("stagingDir and prodDir must be configured")
	}
	staging, err := filepath.Abs(conf.StagingDir)
	if err != nil {
		return fmt.Errorf("invalid stagingDir: %w", err)
	}
	prod, err := filepath.Abs(conf.ProdDir)
	if err != nil {
		return fmt.Errorf("invalid prodDir: %w", err)
	}
	if isWithin(staging, prod) || isWithin(prod, staging) {
		return fmt.Errorf("stagingDir and prodDir must be separate, non-nested directories")
	}

	inputs := map[string]string{
		"ipMapFile":      conf.IPMapFile,
		"routeMapFile":   conf.RouteMapFile,
		"pacRoot":        conf.PACRoot,
		"defaultPACFile": conf.DefaultPACFile,
	}
	for name, p := range inputs {
		if p == "." || !fs.ValidPath(p) {
			return fmt.Errorf("%s must be a relative path inside the data directory, got %q", name, p)
		}
	}
	return nil
}

// isWithin reports whether child is parent or lies below it.
func isWithin(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && filepath.IsLocal(rel)
}

// GetConfig returns the currently loaded configuration.
func GetConfig() *Config {
	return confStorage
}

// ToStorageConfig converts the app config into the subset required by storage.
func (conf *Config) ToStorageConfig() storage.StorageConfig {
	if conf == nil {
		return storage.StorageConfig{}
	}

	return storage.StorageConfig{
		StagingDir:     conf.StagingDir,
		ProdDir:        conf.ProdDir,
		IPMapFile:      conf.IPMapFile,
		RouteMapFile:   conf.RouteMapFile,
		PACRoot:        conf.PACRoot,
		DefaultPACFile: conf.DefaultPACFile,
		ContactInfo:    conf.ContactInfo,
		IgnoreMinors:   conf.IgnoreMinors,
	}
}
