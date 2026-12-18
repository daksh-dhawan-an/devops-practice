package config

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"
)

// ServerConfig holds runtime HTTP server and operational settings.
type ServerConfig struct {
	Port                 string
	MetricsPort          string
	Env                  string
	AppName              string
	AppVersion           string
	GitCommit            string
	ConfigPath           string
	TemplatesDir         string
	StaticDir            string
	SampleInterval       time.Duration
	ShutdownTimeout      time.Duration
	ReadTimeout          time.Duration
	ReadHeaderTimeout    time.Duration
	IdleTimeout          time.Duration
	MaxHeaderBytes       int
	MaxSSEClients        int
	ProbeRateLimitPerMin int
	EnableLoadSim        bool
}

// PortfolioConfig represents all editable portfolio and cluster topology data.
type PortfolioConfig struct {
	Profile         Profile         `json:"profile"`
	Highlights      []Highlight     `json:"highlights"`
	Skills          []Skill         `json:"skills"`
	Projects        []Project       `json:"projects"`
	Experience      []Experience    `json:"experience"`
	Education       []Education     `json:"education"`
	Certifications  []Certification `json:"certifications"`
	Achievements    []Achievement   `json:"achievements"`
	ClusterTopology ClusterTopology `json:"clusterTopology"`
}

// Profile holds personal identity and contact links.
type Profile struct {
	Name              string `json:"name"`
	Handle            string `json:"handle"`
	Title             string `json:"title"`
	Tagline           string `json:"tagline"`
	Location          string `json:"location"`
	Availability      string `json:"availability"`
	AvailabilityState string `json:"availabilityState"`
	AvatarInitials    string `json:"avatarInitials"`
	Email             string `json:"email"`
	Phone             string `json:"phone,omitempty"`
	GitHubURL         string `json:"githubUrl"`
	LinkedInURL       string `json:"linkedinUrl"`
	ResumeURL         string `json:"resumeUrl"`
}

// Highlight represents a top-level engineering KPI card.
type Highlight struct {
	Label  string `json:"label"`
	Value  string `json:"value"`
	Detail string `json:"detail"`
}

// Skill represents a technical competency entry.
type Skill struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	Level    string `json:"level"`
	Focus    string `json:"focus,omitempty"`
	Years    int    `json:"years,omitempty"`
}

// Project represents a DevOps portfolio case study.
type Project struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Category     string   `json:"category"`
	Status       string   `json:"status"`
	Summary      string   `json:"summary"`
	Architecture string   `json:"architecture"`
	Impact       string   `json:"impact"`
	Stack        []string `json:"stack"`
	RepoURL      string   `json:"repoUrl"`
	LiveURL      string   `json:"liveUrl"`
}

// Experience represents a work history item.
type Experience struct {
	Role       string   `json:"role"`
	Company    string   `json:"company"`
	Period     string   `json:"period"`
	Location   string   `json:"location,omitempty"`
	Highlights []string `json:"highlights"`
}

// Education represents an academic credential.
type Education struct {
	Degree      string `json:"degree"`
	Institution string `json:"institution"`
	Period      string `json:"period"`
	Detail      string `json:"detail,omitempty"`
}

// Certification represents a cloud or DevOps credential.
type Certification struct {
	Name   string `json:"name"`
	Issuer string `json:"issuer"`
	Year   string `json:"year,omitempty"`
}

// Achievement represents an award, hackathon, or leadership highlight.
type Achievement struct {
	Title       string `json:"title"`
	Badge       string `json:"badge"`
	Description string `json:"description"`
}

// ClusterTopology holds optional cluster node and pipeline status entries.
type ClusterTopology struct {
	ClusterName string        `json:"clusterName"`
	Provider    string        `json:"provider"`
	Nodes       []ClusterNode `json:"nodes"`
	Pipelines   []PipelineRun `json:"pipelines"`
}

// ClusterNode describes a Kubernetes or infrastructure node summary.
type ClusterNode struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Region string `json:"region"`
	Status string `json:"status"`
	CPU    string `json:"cpu"`
	Mem    string `json:"mem"`
	Pods   int    `json:"pods"`
}

// PipelineRun describes a CI/CD pipeline execution summary.
type PipelineRun struct {
	Name     string `json:"name"`
	Stage    string `json:"stage"`
	Status   string `json:"status"`
	Duration string `json:"duration"`
	Commit   string `json:"commit"`
}

// LoadServerConfig reads server configuration from environment variables with safe defaults.
func LoadServerConfig() ServerConfig {
	env := getEnv("APP_ENV", "production")

	port := normalizePort(getEnv("PORT", "8080"), "8080")
	metricsPort := strings.TrimPrefix(getEnv("METRICS_PORT", "9090"), ":")
	if metricsPort != "" && !isValidPort(metricsPort) {
		metricsPort = "9090"
	}

	intervalMs := getEnvInt("TELEMETRY_INTERVAL_MS", 1500)
	if intervalMs < 500 {
		intervalMs = 500
	}

	maxSSE := getEnvInt("MAX_SSE_CLIENTS", 100)
	if maxSSE < 1 {
		maxSSE = 1
	}

	probeLimit := getEnvInt("PROBE_RATE_LIMIT_PER_MIN", 12)
	if probeLimit < 1 {
		probeLimit = 1
	}

	shutdownSec := getEnvInt("SHUTDOWN_TIMEOUT_SEC", 10)
	if shutdownSec < 1 {
		shutdownSec = 10
	}

	// Default probe simulation to enabled in non-production environments and disabled in production
	// unless explicitly enabled via ENABLE_PROBE_TEST=true.
	defaultProbe := env != "production"

	return ServerConfig{
		Port:                 port,
		MetricsPort:          metricsPort,
		Env:                  env,
		AppName:              getEnv("APP_NAME", "devops-portfolio-dashboard"),
		AppVersion:           getEnv("APP_VERSION", "1.0.0"),
		GitCommit:            getEnv("GIT_COMMIT", "dev"),
		ConfigPath:           getEnv("PORTFOLIO_CONFIG_PATH", ""),
		TemplatesDir:         getEnv("TEMPLATES_DIR", ""),
		StaticDir:            getEnv("STATIC_DIR", ""),
		SampleInterval:       time.Duration(intervalMs) * time.Millisecond,
		ShutdownTimeout:      time.Duration(shutdownSec) * time.Second,
		ReadTimeout:          15 * time.Second,
		ReadHeaderTimeout:    5 * time.Second,
		IdleTimeout:          60 * time.Second,
		MaxHeaderBytes:       1 << 20, // 1 MiB
		MaxSSEClients:        maxSSE,
		ProbeRateLimitPerMin: probeLimit,
		EnableLoadSim:        getEnvBool("ENABLE_PROBE_TEST", defaultProbe),
	}
}

func normalizePort(raw, fallback string) string {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), ":")
	if !isValidPort(trimmed) {
		return fallback
	}
	return trimmed
}

func isValidPort(raw string) bool {
	n, err := strconv.Atoi(raw)
	return err == nil && n >= 1 && n <= 65535
}

// LoadPortfolio loads portfolio JSON from disk when ConfigPath is set (or local config/portfolio.json exists),
// falling back cleanly to the embedded filesystem.
func LoadPortfolio(configPath string, embeddedFS fs.FS, embeddedPath string) (PortfolioConfig, error) {
	var raw []byte
	var err error

	if configPath != "" {
		raw, err = os.ReadFile(configPath)
		if err != nil {
			return PortfolioConfig{}, fmt.Errorf("read portfolio config %q: %w", configPath, err)
		}
	} else if _, statErr := os.Stat("config/portfolio.json"); statErr == nil {
		raw, err = os.ReadFile("config/portfolio.json")
		if err != nil {
			return PortfolioConfig{}, fmt.Errorf("read local config/portfolio.json: %w", err)
		}
	} else {
		raw, err = fs.ReadFile(embeddedFS, embeddedPath)
		if err != nil {
			return PortfolioConfig{}, fmt.Errorf("read embedded portfolio config %q: %w", embeddedPath, err)
		}
	}

	var cfg PortfolioConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return PortfolioConfig{}, fmt.Errorf("parse portfolio json: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return PortfolioConfig{}, fmt.Errorf("validate portfolio config: %w", err)
	}

	return cfg, nil
}

// Validate checks required fields so invalid configs fail fast at startup.
func (p PortfolioConfig) Validate() error {
	if strings.TrimSpace(p.Profile.Name) == "" {
		return fmt.Errorf("profile.name is required")
	}
	if strings.TrimSpace(p.Profile.Title) == "" {
		return fmt.Errorf("profile.title is required")
	}
	if p.Profile.AvatarInitials == "" {
		return fmt.Errorf("profile.avatarInitials is required")
	}
	return nil
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return parsed
}

func getEnvBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return parsed
}
