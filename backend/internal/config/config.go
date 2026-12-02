package config

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

// jwtSecretBlocklist contains known-weak JWT secrets that must not be used in production.
var jwtSecretBlocklist = []string{
	"change-me-in-production",
	"dev-jwt-secret-change-in-prod",
	"",
}

// jwtSecretMinLength is the minimum acceptable length for JWT_SECRET.
const jwtSecretMinLength = 32

type Config struct {
	Port                    string
	DatabaseURL             string
	S3Endpoint              string
	S3Bucket                string
	S3AccessKey             string
	S3SecretKey             string
	S3UsePathStyle          bool
	GitHubClientID          string
	GitHubClientSecret      string
	GitLabClientID          string
	GitLabClientSecret      string
	HuggingFaceClientID     string
	HuggingFaceClientSecret string
	CodebergClientID        string
	CodebergClientSecret    string
	SourceHutClientID       string
	SourceHutClientSecret   string
	JWTSecret               string
	FrontendURL             string
	BaseURL                 string

	// GitHub App credentials for the collective-repository feature. When either
	// is empty the feature is disabled and its endpoints return 501. The private
	// key is a PEM string (PKCS#1 or PKCS#8); supply it via GITHUB_APP_PRIVATE_KEY
	// (literal multi-line value or one with \n escapes, which we unescape).
	GitHubAppID         string
	GitHubAppPrivateKey string

	// GitHubAppSlug is the App's URL slug (github.com/apps/<slug>), used to build
	// the install-handshake redirect. When empty the install route returns 501.
	GitHubAppSlug string

	// GitHubAppWebhookSecret verifies inbound GitHub App webhook deliveries
	// (X-Hub-Signature-256, HMAC over the raw body). When empty, the webhook
	// route returns 501 and no delivery is trusted.
	GitHubAppWebhookSecret string

	// Email: the verification token for a notification address and the notice
	// that a collective invited someone, sent through the provider's HTTP API.
	// Email is on only when all three are set (see email.Settings); otherwise
	// setting an address answers 501 and invitations stay in the app.
	// EMAIL_PROVIDER_API_KEY and EMAIL_LINK_SIGNING_KEY are secrets and are
	// never logged; EMAIL_FROM is the sender, for example
	// "village <village@example.org>".
	EmailProviderAPIKey string
	EmailFrom           string
	EmailLinkSigningKey string

	// Scry: the private integrity-check service. The check is on only when
	// both are set, SCRY_URL is an http or https URL and the secret is at
	// least 32 characters (see scry.Settings). SCRY_SHARED_SECRET is a secret
	// and is never logged.
	ScryURL          string
	ScrySharedSecret string

	// ContributionSnapshotTimeout bounds one contribution snapshot read: the
	// statement timeout of its database transaction and the deadline of the
	// request that issues it. Zero means DefaultContributionSnapshotTimeout
	// (CONTRIBUTION_SNAPSHOT_TIMEOUT, a Go duration such as "30s").
	ContributionSnapshotTimeout time.Duration

	// ContributionSnapshotMaxConcurrent bounds how many contribution snapshots
	// this process builds at once, across all viewers. Zero means the built-in
	// default derived from the database pool size
	// (CONTRIBUTION_SNAPSHOT_MAX_CONCURRENT, a positive integer).
	ContributionSnapshotMaxConcurrent int
}

// Narrow S3 accessors let the raw object adapter depend on storage authority,
// not on the application's broad configuration type.
func (c *Config) ObjectStorageEndpoint() string   { return c.S3Endpoint }
func (c *Config) ObjectStorageBucket() string     { return c.S3Bucket }
func (c *Config) ObjectStorageAccessKey() string  { return c.S3AccessKey }
func (c *Config) ObjectStorageSecretKey() string  { return c.S3SecretKey }
func (c *Config) ObjectStorageUsePathStyle() bool { return c.S3UsePathStyle }

// validateJWTSecret returns an error if the provided secret is empty, blocklisted,
// or shorter than jwtSecretMinLength. This function is extracted so that validation
// logic is independently testable without triggering os.Exit.
func validateJWTSecret(secret string) error {
	for _, blocked := range jwtSecretBlocklist {
		if secret == blocked {
			return fmt.Errorf("config: JWT_SECRET is set to a known-weak value %q — set a strong secret of at least %d characters", blocked, jwtSecretMinLength)
		}
	}
	if len(secret) < jwtSecretMinLength {
		return fmt.Errorf("config: JWT_SECRET must be at least %d characters (got %d)", jwtSecretMinLength, len(secret))
	}
	return nil
}

// The contribution snapshot settings, read by Load.
const (
	// EnvContributionSnapshotTimeout names the snapshot time bound variable.
	EnvContributionSnapshotTimeout = "CONTRIBUTION_SNAPSHOT_TIMEOUT"
	// EnvContributionSnapshotMaxConcurrent names the snapshot concurrency
	// bound variable.
	EnvContributionSnapshotMaxConcurrent = "CONTRIBUTION_SNAPSHOT_MAX_CONCURRENT"

	// DefaultContributionSnapshotTimeout is the snapshot time bound when
	// EnvContributionSnapshotTimeout is unset. Measured reads take about 0.3 s
	// for twelve thousand sessions and 3 to 6 s for a quarter of a million.
	DefaultContributionSnapshotTimeout = 15 * time.Second
	// MinContributionSnapshotTimeout is the shortest accepted time bound. The
	// bound reaches PostgreSQL in whole milliseconds, and a statement_timeout
	// of 0 disables the timeout, so a shorter value would remove the bound.
	MinContributionSnapshotTimeout = time.Millisecond
)

func Load() *Config {
	jwtSecret := os.Getenv("JWT_SECRET")

	snapshotTimeout, err := ParseContributionSnapshotTimeout(os.Getenv(EnvContributionSnapshotTimeout))
	if err != nil {
		log.Fatal(err)
	}
	snapshotMaxConcurrent, err := ParseContributionSnapshotMaxConcurrent(os.Getenv(EnvContributionSnapshotMaxConcurrent))
	if err != nil {
		log.Fatal(err)
	}

	if err := validateJWTSecret(jwtSecret); err != nil {
		log.Fatal(err)
	}

	return &Config{
		Port:                    getEnv("PORT", "8080"),
		DatabaseURL:             getEnv("DATABASE_URL", "postgres://peasant:peasant@localhost:5432/peasant?sslmode=require"),
		S3Endpoint:              getEnv("S3_ENDPOINT", "http://localhost:9000"),
		S3Bucket:                getEnv("S3_BUCKET", "peasant-transcripts"),
		S3AccessKey:             getEnv("S3_ACCESS_KEY", "minioadmin"),
		S3SecretKey:             getEnv("S3_SECRET_KEY", "minioadmin"),
		S3UsePathStyle:          getEnv("S3_USE_PATH_STYLE", "true") == "true",
		GitHubClientID:          getEnv("GITHUB_CLIENT_ID", ""),
		GitHubClientSecret:      getEnv("GITHUB_CLIENT_SECRET", ""),
		GitLabClientID:          getEnv("GITLAB_CLIENT_ID", ""),
		GitLabClientSecret:      getEnv("GITLAB_CLIENT_SECRET", ""),
		HuggingFaceClientID:     getEnv("HUGGINGFACE_CLIENT_ID", ""),
		HuggingFaceClientSecret: getEnv("HUGGINGFACE_CLIENT_SECRET", ""),
		CodebergClientID:        getEnv("CODEBERG_CLIENT_ID", ""),
		CodebergClientSecret:    getEnv("CODEBERG_CLIENT_SECRET", ""),
		SourceHutClientID:       getEnv("SOURCEHUT_CLIENT_ID", ""),
		SourceHutClientSecret:   getEnv("SOURCEHUT_CLIENT_SECRET", ""),
		JWTSecret:               jwtSecret,
		FrontendURL:             getEnv("FRONTEND_URL", "https://localhost"),
		BaseURL:                 getEnv("BASE_URL", "https://localhost"),
		GitHubAppID:             getEnv("GITHUB_APP_ID", ""),
		GitHubAppPrivateKey:     normalizePEM(getEnv("GITHUB_APP_PRIVATE_KEY", "")),
		GitHubAppSlug:           getEnv("GITHUB_APP_SLUG", ""),
		GitHubAppWebhookSecret:  getEnv("GITHUB_APP_WEBHOOK_SECRET", ""),
		EmailProviderAPIKey:     getEnv("EMAIL_PROVIDER_API_KEY", ""),
		EmailFrom:               getEnv("EMAIL_FROM", ""),
		EmailLinkSigningKey:     getEnv("EMAIL_LINK_SIGNING_KEY", ""),
		ScryURL:                 getEnv("SCRY_URL", ""),
		ScrySharedSecret:        getEnv("SCRY_SHARED_SECRET", ""),

		ContributionSnapshotTimeout:       snapshotTimeout,
		ContributionSnapshotMaxConcurrent: snapshotMaxConcurrent,
	}
}

// ParseContributionSnapshotTimeout reads EnvContributionSnapshotTimeout. Empty
// means unset (zero, so the handler applies DefaultContributionSnapshotTimeout);
// anything else must be a Go duration of at least
// MinContributionSnapshotTimeout.
func ParseContributionSnapshotTimeout(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < MinContributionSnapshotTimeout {
		return 0, fmt.Errorf("config: %s must be a duration of at least %s such as \"30s\" (got %q) - fix or unset it; unset uses %s",
			EnvContributionSnapshotTimeout, MinContributionSnapshotTimeout, raw, DefaultContributionSnapshotTimeout)
	}
	return d, nil
}

// ParseContributionSnapshotMaxConcurrent reads
// EnvContributionSnapshotMaxConcurrent. Empty means unset (zero, so the handler
// derives a default from the pool size); anything else must be a positive integer.
func ParseContributionSnapshotMaxConcurrent(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("config: %s must be a positive integer (got %q) - fix or unset it; unset derives a bound from the database pool size",
			EnvContributionSnapshotMaxConcurrent, raw)
	}
	return n, nil
}

// normalizePEM converts an env-supplied private key that uses literal "\n"
// escapes (common when a multi-line PEM is stored in a single-line secret) back
// into real newlines so the PEM parser accepts it. A value that already
// contains real newlines is returned unchanged.
func normalizePEM(s string) string {
	if s == "" || strings.Contains(s, "\n") {
		return s
	}
	return strings.ReplaceAll(s, `\n`, "\n")
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
